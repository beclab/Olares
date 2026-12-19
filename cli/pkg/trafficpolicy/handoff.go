package trafficpolicy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (r *Rollout) WaitForMiddleware(ctx context.Context, c client.Client) error {
	return waitForHandoff(ctx, c, r, "middleware", "", "")
}

// Settings pins the account UID before installing BFL. Admission
// independently verifies that UID against the live User and both namespaces.
func (r *Rollout) WaitForFirstTenant(ctx context.Context, c client.Client, user string) error {
	if len(validation.IsDNS1123Label(user)) != 0 {
		return fmt.Errorf("invalid initial tenant")
	}
	var ns core.Namespace
	key := client.ObjectKey{Name: "user-space-" + user}
	if err := c.Get(ctx, key, &ns); err != nil {
		return err
	}
	id := types.UID(ns.Labels[tenantUID])
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive ||
		ns.Labels["bytetrade.io/ns-owner"] != user || ns.Labels["bytetrade.io/ns-type"] != "user-space" || id == "" {
		return fmt.Errorf("unverified initial tenant namespace")
	}
	return waitForHandoff(ctx, c, r, "install", user, id)
}

func WaitForTenantUpgrade(ctx context.Context, c client.Client, user string, id types.UID) error {
	return waitForHandoff(ctx, c, nil, "upgrade", user, id)
}

// Only the registration owner can answer. Bind each answer to the rollout,
// the step and a single request, including retries of the same installation.
func waitForHandoff(ctx context.Context, c client.Client, r *Rollout, step, user string, id types.UID) error {
	const requestKey = "access.olares.io/handoff-request"
	const resultKey = "access.olares.io/handoff-ready"
	const complete = "access.olares.io/helm-complete"
	var cm core.ConfigMap
	key := client.ObjectKey{Namespace: Namespace, Name: "traffic-policy-status"}
	if err := c.Get(ctx, key, &cm); err != nil {
		return err
	}
	rev, uid := cm.Annotations["revision"], cm.Annotations[installation]
	if cm.UID == "" || rev == "" || uid == "" || cm.DeletionTimestamp != nil ||
		step != "upgrade" && (r == nil || r.receiptUID != cm.UID || r.revision != rev || string(r.uid) != uid) ||
		step != "middleware" && (cm.Annotations[complete] != rev || id == "" || strings.Contains(string(id), "/") || len(validation.IsDNS1123Label(user)) != 0) {
		return fmt.Errorf("invalid traffic handoff")
	}
	deadline := time.Now().Add(5 * time.Minute)
	req := strings.Join([]string{rev, string(uuid.NewUUID()), deadline.UTC().Format(time.RFC3339), step, user, string(id)}, "/")
	// Test only the rollout fields. The network controller can update its
	// receipt concurrently without invalidating this request.
	patch, err := json.Marshal([]map[string]string{
		{"op": "test", "path": "/metadata/uid", "value": string(cm.UID)},
		{"op": "test", "path": "/metadata/annotations/access.olares.io~1network-installation", "value": uid},
		{"op": "test", "path": "/metadata/annotations/revision", "value": rev},
		{"op": "add", "path": "/metadata/annotations/access.olares.io~1handoff-request", "value": req},
	})
	if err != nil {
		return err
	}
	if err := c.Patch(ctx, &cm, client.RawPatch(types.JSONPatchType, patch)); err != nil {
		return err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(req)))
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		var current core.ConfigMap
		if err := c.Get(ctx, key, &current); err != nil {
			return false, err
		}
		if current.UID != cm.UID || current.DeletionTimestamp != nil || current.Annotations[installation] != uid ||
			current.Annotations["revision"] != rev || current.Annotations[requestKey] != req || step != "middleware" && current.Annotations[complete] != rev {
			return false, fmt.Errorf("superseded traffic handoff")
		}
		var g admission.ValidatingWebhookConfiguration
		if err := c.Get(ctx, client.ObjectKey{Name: "access-guard"}, &g); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		if g.DeletionTimestamp != nil || g.Annotations["access.olares.io/installation"] != uid {
			return false, fmt.Errorf("foreign access guard")
		}
		answer, stamp, _ := strings.Cut(g.Annotations[resultKey], "/")
		if answer != digest {
			return false, nil
		}
		verified, err := time.Parse(time.RFC3339, stamp)
		if err != nil || time.Since(verified) > 15*time.Second || time.Until(verified) > 5*time.Second || !time.Now().Before(deadline) {
			return false, fmt.Errorf("expired traffic handoff")
		}
		return true, nil
	})
}
