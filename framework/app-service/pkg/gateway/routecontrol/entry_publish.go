package routecontrol

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/json"
)

const (
	entryControl    = "os-app-access"
	installationKey = "access.olares.io/network-installation"
)

// The enrollment writer is independent of the route controller. Read its
// receipt by namespace and registry UID. No label on a registry grants access.
func liveEntry(ctx context.Context, c client.Reader, r *srr.SharedRouteRegistry) (entryPlan, error) {
	var ns, control core.Namespace
	var approvals core.ConfigMap
	var b EntryBinding
	for _, v := range []struct {
		key client.ObjectKey
		dst client.Object
	}{
		{client.ObjectKey{Name: entryControl}, &control},
		{client.ObjectKey{Name: r.Namespace}, &ns},
		{client.ObjectKey{Namespace: entryControl, Name: "entry-" + r.Namespace}, &approvals},
	} {
		if err := c.Get(ctx, v.key, v.dst); err != nil {
			return entryPlan{}, err
		}
		if v.dst.GetUID() == "" || v.dst.GetDeletionTimestamp() != nil {
			return entryPlan{}, fmt.Errorf("entry dependency unavailable")
		}
	}
	raw := approvals.Data[string(r.UID)]
	if issues, err := json.UnmarshalStrict([]byte(raw), &b); err != nil || len(issues) != 0 ||
		ns.UID != b.NamespaceUID || ns.Status.Phase != core.NamespaceActive || ns.Labels[entryNamespaceLabel] != "true" ||
		ns.Annotations[installationKey] != string(control.UID) || approvals.Annotations[installationKey] != string(control.UID) ||
		r.Annotations[entrySeed] != string(ns.UID) {
		return entryPlan{}, fmt.Errorf("missing or stale entry receipt")
	}
	plan, err := b.compile(r)
	if err != nil {
		return entryPlan{}, err
	}
	live, user, err := entryOwnerState(ctx, c, b.Owner)
	if err != nil || live.Zone != b.Zone || live.OwnerUID != b.OwnerUID || live.CreatorUID != b.CreatorUID ||
		(r.Name == wizardEntry && live.CreatorUID == "" && user.Annotations["bytetrade.io/wizard-status"] == "completed") {
		return entryPlan{}, fmt.Errorf("entry owner changed")
	}
	if err := entryGatewayReady(ctx, c, plan.auth != nil); err != nil {
		return entryPlan{}, err
	}
	uid, err := readyReceiver(ctx, c, r.Namespace, r.Spec.Upstream.ServiceName, r.Spec.Upstream.Port)
	if err != nil || uid != b.ServiceUID {
		return entryPlan{}, fmt.Errorf("entry backend unavailable")
	}
	if b.AssertionFrontendUID != "" {
		var frontend apps.Deployment
		if err := c.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: "olares-app-deployment"}, &frontend); err != nil || frontend.UID != b.AssertionFrontendUID || frontend.DeletionTimestamp != nil || frontend.Spec.Template.Annotations["access.olares.io/assertion-proxy"] != "v1" || frontend.Generation != frontend.Status.ObservedGeneration || frontend.Status.UpdatedReplicas == 0 || frontend.Status.UpdatedReplicas != frontend.Status.Replicas || frontend.Status.AvailableReplicas != frontend.Status.Replicas {
			return entryPlan{}, fmt.Errorf("frontend assertion receiver changed")
		}
	}
	if plan.auth != nil {
		if err := verifyEntryGrant(ctx, c, r.Namespace, b.GrantUID); err != nil {
			return entryPlan{}, err
		}
		uid, err = readyReceiver(ctx, c, authNamespace, authBackend, 9091)
		if err != nil || uid != b.AuthUID {
			return entryPlan{}, fmt.Errorf("verification backend unavailable")
		}
	}
	return plan, nil
}

// Withdraw the serving route before releasing its security policy. Do not
// remove another controller's object, even if the names happen to match.
func withdrawEntry(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry) error {
	http := gatewayGVK.GroupVersion().WithKind("HTTPRoute")
	for _, obj := range []struct {
		gvk    schema.GroupVersionKind
		suffix string
	}{
		{http, ""}, {http, "-l4-authz"}, {securityPolicyGVK, "-entry-auth"}, {backendTrafficPolicyGVK, "-upgrade"},
	} {
		o := new(unstructured.Unstructured)
		o.SetGroupVersionKind(obj.gvk)
		o.SetNamespace(r.Namespace)
		o.SetName(r.Name + obj.suffix)
		setOwnerSRR(o, r)
		gone, err := syncEntry(ctx, c, o, "", true)
		if err != nil || !gone {
			return err
		}
	}
	return nil
}

func publishEntry(ctx context.Context, c *entryObservation, p entryPlan) (bool, error) {
	// A policy can report Accepted only after its target exists. While it
	// converges publish a route with no backend, including on drift.
	ready := true
	for _, item := range []struct {
		obj     *unstructured.Unstructured
		section string
	}{
		{p.auth, authSection}, {p.policy, businessSection}, {p.upgrade, businessSection},
	} {
		if item.obj == nil {
			continue
		}
		ok, err := syncEntry(ctx, c, item.obj, item.section, false)
		// Preserve an accepted route only if no missing or changed dependency
		// has already been observed. A failed policy write still fails closed.
		if ready && c.retry != nil {
			return false, c.retry
		}
		if err != nil {
			_, withdrawErr := syncEntry(ctx, c, p.business, businessSection, true)
			return false, errors.Join(err, withdrawErr)
		}
		ready = ready && ok
	}
	business := p.business
	if !ready {
		business = business.DeepCopy()
		// No filters or backends. A matched request cannot reach a service.
		if err := unstructured.SetNestedSlice(business.Object, []any{map[string]any{"matches": []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/"}}}}}, "spec", "rules"); err != nil {
			return false, err
		}
	}
	ok, err := syncEntry(ctx, c, business, businessSection, false)
	return ready && ok, err
}

// L4 requires proof that the desktop passed the entry authorization checks.
func acceptedEntry(name string) ReconcileResult {
	reason := ReasonReconciled
	if name == "sys-desktop" {
		reason = "DesktopEntryAuthorizationReady"
	}
	return ReconcileResult{Status: metav1.ConditionTrue, Reason: reason, Message: "Entry references accepted", HTTPRouteName: name}
}

func reconcileSystemEntry(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry) (reconcile.Result, error) {
	retry := reconcile.Result{RequeueAfter: 15 * time.Second}
	result := ReconcileResult{Status: metav1.ConditionFalse, Reason: "AwaitingDataPlane", Message: "Entry dependencies are not ready"}
	observation := &entryObservation{Client: c}
	plan, err := liveEntry(ctx, observation, r)
	if observation.retry != nil {
		return reconcile.Result{}, observation.retry
	}
	if err != nil {
		err = withdrawEntry(ctx, c, r)
	} else {
		var ready bool
		ready, err = publishEntry(ctx, observation, plan)
		if observation.retry != nil {
			return reconcile.Result{}, observation.retry
		}
		if ready && err == nil {
			result = acceptedEntry(r.Name)
		}
	}
	// Clear stale readiness even when a write failed during convergence.
	return retry, errors.Join(err, UpdateSRRStatus(ctx, c, r, result))
}

func systemRegistry(r *srr.SharedRouteRegistry) bool {
	_, known := systems[r.Name]
	return known && strings.HasPrefix(r.Namespace, "user-space-")
}
