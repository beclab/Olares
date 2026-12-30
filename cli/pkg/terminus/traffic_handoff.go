package terminus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	admission "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

const (
	scope     = "access.olares.io/network-uid"
	writer    = "olares-network-writer"
	managedBy = "app.kubernetes.io/managed-by"
)

type Bootstrap struct{ Node, Pin string }

func guarded(ctx context.Context, k kubernetes.Interface) error {
	api := k.AdmissionregistrationV1()
	for _, name := range []string{writer, "olares-network-enrollment", "olares-mesh-writer", "olares-citus-bootstrap", "olares-system-declarations"} {
		p, err := api.ValidatingAdmissionPolicies().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return err
		}
		b, err := api.ValidatingAdmissionPolicyBindings().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if p.DeletionTimestamp != nil || p.Spec.FailurePolicy == nil || *p.Spec.FailurePolicy != admission.Fail || len(p.Spec.Validations) == 0 ||
			p.Status.ObservedGeneration != p.Generation || p.Status.TypeChecking != nil && len(p.Status.TypeChecking.ExpressionWarnings) > 0 ||
			b.DeletionTimestamp != nil || b.Spec.PolicyName != name || b.Spec.MatchResources != nil || !slices.Contains(b.Spec.ValidationActions, admission.Deny) {
			return fmt.Errorf("network guard %s not ready", name)
		}
	}
	return nil
}

// grantWriter binds the executor to a verified namespace. Only the controller
// can compute or replace policies there.
func (r *Rollout) grantWriter(ctx context.Context, k kubernetes.Interface, name string, uid types.UID, owner string) error {
	if r.uid == "" || r.account == "" || uid == "" {
		return errors.New("invalid network handoff")
	}
	if !r.guarded {
		if err := guarded(ctx, k); err != nil {
			return err
		}
	}
	ns, err := k.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if ns.UID != uid || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || ns.Labels["bytetrade.io/ns-owner"] != owner {
		return errors.New("target changed")
	}
	switch name {
	case Namespace:
		if !ownedIdentity(ns) || ns.UID != r.uid || ns.Annotations[executorUID] != string(r.account) || ns.Labels["access.olares.io/managed"] != "true" {
			return errors.New("traffic controller namespace changed")
		}
	case "os-gpu":
		if !gpuNamespace(ns) {
			return errors.New("GPU release changed")
		}
	}
	enrolled := ns.Labels[scope] == string(ns.UID) && ns.Annotations[installation] == string(r.uid)
	if !enrolled && (ns.Labels[scope] != "" || ns.Annotations[installation] != "") {
		return errors.New("foreign enrollment")
	}
	if r.sources[name] == uid {
		if err := r.role(ctx, k, name, "olares-mesh-observer"); err != nil {
			return err
		}
		if r.PlatformNamespaces[name].MeshWriter {
			if err := r.role(ctx, k, name, "olares-mesh-writer"); err != nil {
				return err
			}
		}
	}
	if err := r.role(ctx, k, name, writer); err != nil {
		return err
	}
	const enabled = "gateway.olares.io/entry-enabled"
	if enrolled && (owner == "" || ns.Labels[enabled] == "true") {
		return nil
	}
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	if ns.Annotations == nil {
		ns.Annotations = map[string]string{}
	}
	ns.Labels[scope] = string(ns.UID)
	ns.Annotations[installation] = string(r.uid)
	if owner != "" {
		ns.Labels[enabled] = "true"
	} else if r.PlatformNamespaces[name].Peer {
		ns.Annotations[peerKey] = "peer"
	}
	_, err = k.CoreV1().Namespaces().Update(ctx, ns, meta.UpdateOptions{})
	return err
}

var errUnverifiedController = errors.New("unverified traffic controller")

// Wait for the entire release, including the current generation on upgrades.
// The readiness probe is backed by TPC's per-namespace reconciliation results.
func (r *Rollout) waitController(ctx context.Context, k kubernetes.Interface) error {
	r.projection = ""
	timeout := 90 * time.Second
	if r.upgrade {
		// Existing tenants can require several rounds of legacy policy removal.
		timeout = 3 * time.Minute
	}
	return waitReady(ctx, timeout, "traffic controller", func(ctx context.Context) error {
		d, err := k.AppsV1().Deployments(Namespace).Get(ctx, Name, meta.GetOptions{})
		if err != nil {
			return err
		}
		r.projection, err = r.controllerRevision(d)
		return err
	})
}

func (r *Rollout) controllerRevision(d *apps.Deployment) (string, error) {
	if d.DeletionTimestamp != nil || d.Annotations[installation] != string(r.uid) || !helmOwned(d, Chart, Namespace) || d.Spec.Template.Spec.ServiceAccountName != Name || len(d.Spec.Template.Spec.Containers) != 1 || d.Spec.Template.Spec.Containers[0].Image != r.image {
		return "", errUnverifiedController
	}
	var revision string
	for _, env := range d.Spec.Template.Spec.Containers[0].Env {
		if env.Name == "TRAFFIC_PROJECTION" && len(env.Value) == 64 {
			revision = env.Value
		}
	}
	if revision == "" {
		return "", fmt.Errorf("%w: missing access release revision", errUnverifiedController)
	}
	st := d.Status
	if d.Generation < 1 || st.ObservedGeneration != d.Generation || st.Replicas != 1 || st.UpdatedReplicas != 1 || st.AvailableReplicas != 1 || st.ReadyReplicas != 1 {
		return "", errors.New("waiting for current traffic controller rollout")
	}
	return revision, nil
}
