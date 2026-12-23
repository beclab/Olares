package routecontrol

import (
	"context"
	"reflect"
	"slices"
	"strings"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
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
	hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if !slices.Contains(hosts, host) || len(rules) != 1 {
		return false
	}
	rule, _ := rules[0].(map[string]any)
	if !reflect.DeepEqual(rule["backendRefs"], []any{entryBackend(key.Namespace, "wizard", 80)}) {
		return false
	}
	key.Name = "wizard"
	var d apps.Deployment
	if c.Get(ctx, key, &d) != nil || d.DeletionTimestamp != nil || d.Generation != d.Status.ObservedGeneration ||
		d.Status.AvailableReplicas < 1 || d.Status.UpdatedReplicas < 1 {
		return false
	}
	var endpoints discovery.EndpointSliceList
	if c.List(ctx, &endpoints, client.InNamespace(key.Namespace), client.MatchingLabels{discovery.LabelServiceName: key.Name}) != nil {
		return false
	}
	for _, slice := range endpoints.Items {
		if slice.DeletionTimestamp != nil || !slices.ContainsFunc(slice.Ports, func(p discovery.EndpointPort) bool {
			return ptr.Deref(p.Port, 0) == 80 && ptr.Deref(p.Protocol, core.ProtocolTCP) == core.ProtocolTCP
		}) {
			continue
		}
		for _, ep := range slice.Endpoints {
			if len(ep.Addresses) > 0 && ptr.Deref(ep.Conditions.Ready, false) && !ptr.Deref(ep.Conditions.Terminating, false) {
				return true
			}
		}
	}
	return false
}

// Wake the exact Wizard when admission publishes or withdraws its UID grant.
// The event is a hint only. reconcileEntry revalidates all live dependencies.
func wizardGrantRequests(_ context.Context, obj client.Object) []reconcile.Request {
	ns, ok := strings.CutPrefix(obj.GetName(), "entry-auth-")
	if !ok || obj.GetNamespace() != authNamespace || !strings.HasPrefix(ns, "user-space-") {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: ns, Name: wizardEntry}}}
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
		ns.Labels[security.TenantUID] != string(b.OwnerUID) || ns.Name != "user-space-"+b.Owner ||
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
