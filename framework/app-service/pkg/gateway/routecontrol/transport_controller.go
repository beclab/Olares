package routecontrol

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The route publisher waits for the exact transport contract before attaching the
// HTTPRoute. It has no write path to NetworkPolicy, including during withdrawal.
func observeRouteTransport(ctx context.Context, c client.Reader, route *srrv1alpha1.SharedRouteRegistry, desired []netv1.NetworkPolicy) error {
	key := client.ObjectKeyFromObject(route)
	labels := transportLabels(key)
	var current netv1.NetworkPolicyList
	if err := c.List(ctx, &current, client.MatchingLabels(labels)); err != nil {
		return err
	}
	live := make(map[client.ObjectKey]*netv1.NetworkPolicy, len(current.Items))
	for i := range current.Items {
		p := &current.Items[i]
		live[client.ObjectKeyFromObject(p)] = p
	}
	for i := range desired {
		p := &desired[i]
		if security.IsProjectedHTTPTransport(p) {
			converged, err := mesh.HTTPMeshTransportConverged(ctx, c, p.Namespace)
			if err != nil {
				return err
			}
			if converged {
				continue
			}
		}
		id := client.ObjectKeyFromObject(p)
		got := live[id]
		if got == nil || !got.DeletionTimestamp.IsZero() || !apiequality.Semantic.DeepEqual(got.Spec, p.Spec) {
			return fmt.Errorf("waiting for network controller policy %s", id)
		}
		delete(live, id)
	}
	if len(live) != 0 {
		return fmt.Errorf("waiting for obsolete transport for %s to be withdrawn", key)
	}
	if route.Spec.RouteMode == srrv1alpha1.RouteModeDirect {
		// The shared legacy ingress may still serve another registry.
		return nil
	}
	var legacy netv1.NetworkPolicy
	err := c.Get(ctx, client.ObjectKey{Namespace: networkPolicyNamespace(route, nil), Name: NetworkPolicyName}, &legacy)
	if err == nil {
		return fmt.Errorf("waiting for legacy gateway ingress to retire")
	}
	return client.IgnoreNotFound(err)
}

// SyncRouteTransports is run only by the network policy controller. The complete
// inventory also recovers cross-namespace orphans after a controller outage.
func SyncRouteTransports(ctx context.Context, c client.Client) error {
	var routes srrv1alpha1.SharedRouteRegistryList
	if err := c.List(ctx, &routes); err != nil && !meta.IsNoMatchError(err) && !apierrors.IsNotFound(err) {
		return err
	}
	owners := make(map[string]bool, len(routes.Items))
	upstreams := make(map[string]bool)
	var result error
	for i := range routes.Items {
		r := &routes.Items[i]
		key := client.ObjectKeyFromObject(r)
		owners[transportLabels(key)[routeTransportLabel]] = true
		if r.DeletionTimestamp.IsZero() && (r.Spec.RouteMode == "" || r.Spec.RouteMode == srrv1alpha1.RouteModeGateway) {
			upstreams[networkPolicyNamespace(r, nil)] = true
		}
		if err := reconcileRouteTransport(ctx, c, GatewayRef{}, r); err != nil {
			result = errors.Join(result, fmt.Errorf("%s: %w", key, err))
		}
	}
	var policies netv1.NetworkPolicyList
	if err := c.List(ctx, &policies, client.MatchingLabels{ManagedByLabel: ManagedByValue, RouteControlComponentLabel: RouteControlComponentValue}); err != nil {
		return errors.Join(result, err)
	}
	for i := range policies.Items {
		p := &policies.Items[i]
		owner := p.Labels[routeTransportLabel]
		orphanRoute := owner != "" && !owners[owner] && strings.HasPrefix(p.Name, "olares-route-"+owner+"-")
		orphanLegacy := p.Name == NetworkPolicyName && !upstreams[p.Namespace]
		if !orphanRoute && !orphanLegacy {
			continue
		}
		result = errors.Join(result, client.IgnoreNotFound(c.Delete(ctx, p, client.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion})))
	}
	return result
}

func reconcileRouteTransport(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) error {
	key := client.ObjectKeyFromObject(srr)
	if !srr.DeletionTimestamp.IsZero() || srr.Spec.RouteMode == srrv1alpha1.RouteModeDirect {
		return pruneMeshTransport(ctx, c, key, nil)
	}
	bootstrap, full, planErr := desiredRouteTransports(ctx, c, gw, srr)
	// If the backend becomes invalid, replace the previous plan even when
	// validation failed. Only verified first-login dependencies may survive.
	keep, err := upsertMeshTransports(ctx, c, key, bootstrap)
	if err != nil {
		return errors.Join(err, pruneMeshTransport(ctx, c, key, nil))
	}
	applied, err := upsertMeshTransports(ctx, c, key, full)
	if err == nil {
		maps.Copy(keep, applied)
	}
	err = errors.Join(err, pruneMeshTransport(ctx, c, key, keep))
	if err == nil && planErr == nil {
		err = removeLegacyGatewayIngress(ctx, c, networkPolicyNamespace(srr, nil))
	}
	return errors.Join(planErr, err)
}

func desiredRouteTransports(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) ([]netv1.NetworkPolicy, []netv1.NetworkPolicy, error) {
	if (srr.Spec.RouteMode != "" && srr.Spec.RouteMode != srrv1alpha1.RouteModeGateway) || len(srr.Spec.HostPatterns) == 0 || srr.Spec.Upstream.ServiceName == "" ||
		(isSystemDesktopRoute(srr) && srrAuthMode(srr) != gateway.AuthModeExtAuth) ||
		(isApplicationSRR(srr) && !needsL4Authz(srr) && srrAuthMode(srr) != gateway.AuthModeNone) {
		return nil, nil, fmt.Errorf("invalid gateway route")
	}
	if err := validateL4AuthzAuthorities(ctx, c, srr); err != nil {
		return nil, nil, err
	}
	bootstrap, err := systemLoginTransport(ctx, c, srr)
	if err != nil {
		return nil, nil, err
	}
	ns := networkPolicyNamespace(srr, nil)
	var svc corev1.Service
	if err = c.Get(ctx, client.ObjectKey{Namespace: ns, Name: srr.Spec.Upstream.ServiceName}, &svc); err != nil {
		return bootstrap, nil, err
	}
	port, err := resolveServicePort(&svc, srr.Spec.Upstream)
	if err != nil {
		return bootstrap, nil, err
	}
	if ns != srr.Namespace {
		want := backendReferenceGrant(srr, ns, svc.Name)
		if err := verifyRouteDependency(ctx, c, want); err != nil {
			return bootstrap, nil, err
		}
	}
	if err := httpRouteMeshDependenciesReady(ctx, c, ns, srr); err != nil {
		return bootstrap, nil, err
	}
	if !isApplicationSRR(srr) || srrAuthMode(srr) != gateway.AuthModeNone {
		want := desiredSharedRouteSecurityPolicy(srr)
		if isApplicationSRR(srr) {
			want = desiredApplicationExtAuthSecurityPolicy(srr)
		}
		if want == nil {
			return bootstrap, nil, fmt.Errorf("missing entry authorization")
		}
		want.SetGroupVersionKind(securityPolicyGVK)
		if err := verifyRouteDependency(ctx, c, want); err != nil {
			return bootstrap, nil, err
		}
	}
	var settings *meshTransportBackend
	if isSettingsSaveEntrance(gw, srr) {
		if candidate, err := readySettingsSaveBackend(ctx, c); err == nil && candidate != nil {
			key := client.ObjectKeyFromObject(srr)
			var grant unstructured.Unstructured
			grant.SetGroupVersionKind(referenceGrantGVK)
			if err := c.Get(ctx, client.ObjectKey{Namespace: settingsSaveNamespace, Name: "allow-settings-save-" + transportLabels(key)[routeTransportLabel]}, &grant); err == nil && grant.GetDeletionTimestamp().IsZero() && maps.Equal(grant.GetLabels(), transportLabels(key)) && unstructuredSpecEqual(grant.Object["spec"], settingsSaveGrantSpec(key)) {
				settings = candidate
			}
		}
	}
	policies, err := routeTransportPolicies(ctx, c, gw, srr, &svc, port, settings)
	return bootstrap, policies, err
}

func verifyRouteDependency(ctx context.Context, c client.Reader, want *unstructured.Unstructured) error {
	var live unstructured.Unstructured
	live.SetGroupVersionKind(want.GroupVersionKind())
	if err := c.Get(ctx, client.ObjectKeyFromObject(want), &live); err != nil {
		return err
	}
	if !live.GetDeletionTimestamp().IsZero() || live.GetLabels()[ManagedByLabel] != ManagedByValue ||
		live.GetLabels()[InstanceLabel] != want.GetLabels()[InstanceLabel] || !reflect.DeepEqual(live.Object["spec"], want.Object["spec"]) {
		return fmt.Errorf("%s %s does not match the route", live.GetKind(), client.ObjectKeyFromObject(want))
	}
	return nil
}

// removeLegacyGatewayIngress completes the transition to verified
// per-route transport policies.
func removeLegacyGatewayIngress(ctx context.Context, c client.Client, namespace string) error {
	var policy netv1.NetworkPolicy
	key := client.ObjectKey{Namespace: namespace, Name: NetworkPolicyName}
	if err := c.Get(ctx, key, &policy); err != nil {
		return client.IgnoreNotFound(err)
	}
	if policy.Labels[ManagedByLabel] != ManagedByValue ||
		policy.Labels[RouteControlComponentLabel] != RouteControlComponentValue {
		return fmt.Errorf("legacy gateway NetworkPolicy %s has another owner", key)
	}
	return client.IgnoreNotFound(c.Delete(ctx, &policy, client.Preconditions{UID: &policy.UID, ResourceVersion: &policy.ResourceVersion}))
}
