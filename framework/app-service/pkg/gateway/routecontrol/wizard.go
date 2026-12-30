package routecontrol

import (
	"context"
	"reflect"
	"slices"
	"strings"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const wizardEntry = "sys-wizard"

// WizardReady is for publication of the activation link, never an authorization
// decision. Reject stale status, a replaced route, or a backend with no ready Pod.
func WizardReady(ctx context.Context, c client.Reader, owner, host string) bool {
	key := client.ObjectKey{Namespace: "user-space-" + owner, Name: wizardEntry}
	var r srr.SharedRouteRegistry
	if c.Get(ctx, key, &r) != nil || r.DeletionTimestamp != nil || r.UID == "" || r.Generation <= 0 ||
		r.Status.ObservedGeneration != r.Generation || r.Status.HTTPRouteName != wizardEntry ||
		!slices.Contains(r.Spec.HostPatterns, host) || r.Spec.Upstream.ServiceName != "wizard" || r.Spec.Upstream.Port != 80 {
		return false
	}
	ready := meta.FindStatusCondition(r.Status.Conditions, ConditionReady)
	if ready == nil || ready.Status != metav1.ConditionTrue || ready.ObservedGeneration != r.Generation || ready.Reason != ReasonReconciled {
		return false
	}
	route := new(unstructured.Unstructured)
	route.SetGroupVersionKind(gatewayGVK.GroupVersion().WithKind("HTTPRoute"))
	if c.Get(ctx, key, route) != nil || !metav1.IsControlledBy(route, &r) || route.GetLabels()[entryLabel] != string(r.UID) ||
		!entryAccepted(route, businessSection) {
		return false
	}
	plan, err := liveEntry(ctx, c, &r)
	return err == nil && reflect.DeepEqual(route.Object["spec"], plan.business.Object["spec"])
}

func entryNamespaceRequests(_ context.Context, obj client.Object) []reconcile.Request {
	owner, ok := strings.CutPrefix(obj.GetName(), "user-space-")
	if !ok || owner == "" || obj.GetLabels()[entryNamespaceLabel] != "true" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: owner}}}
}

// A guest hostname is never carried forward to the permanent account.
// Only retire an exact system seed in the same tenant incarnation.
func retireWizard(ctx context.Context, c client.Client, ns *core.Namespace, b EntryBinding, creator string, r *srr.SharedRouteRegistry) error {
	if r.UID == "" || r.ResourceVersion == "" || r.DeletionTimestamp != nil || b.OwnerUID == "" ||
		ns.UID == "" || ns.Labels[entryNamespaceLabel] != "true" || r.Annotations[entrySeed] != string(ns.UID) || ns.Name != "user-space-"+b.Owner ||
		r.Namespace != ns.Name || r.Name != wizardEntry || r.Labels[ManagedByLabel] != ManagedByValue ||
		r.Labels["gateway.olares.io/system-plane"] != "true" || r.Annotations["gateway.olares.io/extauth-user"] != b.Owner ||
		r.Spec.Upstream.ServiceName != "wizard" || r.Spec.Upstream.Port != 80 ||
		r.Spec.EntranceClass != srr.EntranceClassApplication || r.Spec.RouteMode != srr.RouteModeGateway ||
		len(r.OwnerReferences) != 0 || len(r.Spec.HostPatterns) == 0 || r.Spec.Upstream.ServiceNamespace != "" || r.Spec.Upstream.PortName != "" {
		return nil
	}
	prefix := "wizard."
	if strings.HasPrefix(r.Spec.HostPatterns[0], "wizard-"+b.Owner+".") {
		if creator == "" || creator == b.Owner {
			return nil
		}
		parent, err := entryOwner(ctx, c, creator)
		if err != nil {
			return client.IgnoreNotFound(err)
		}
		if parent.CreatorUID != "" || parent.Zone == "" {
			return nil
		}
		prefix = "wizard-" + b.Owner + "."
		b.Zone = parent.Zone
	}
	local, _, _ := strings.Cut(b.Zone, ".")
	if !slices.Equal(r.Spec.HostPatterns, slices.Compact([]string{prefix + b.Zone, prefix + local + ".olares.local"})) {
		return nil
	}
	return client.IgnoreNotFound(c.Delete(ctx, r, client.Preconditions{UID: &r.UID, ResourceVersion: &r.ResourceVersion}))
}
