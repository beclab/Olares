package routecontrol

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/cluster"
	gateway "github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	application "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A stale Ready condition must not leave an unverified HTTP backend attached.
func reconcileMeshedShared(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, pin types.UID) (ReconcileResult, error) {
	pending := ReconcileResult{Status: meta.ConditionFalse, Reason: "AwaitingMesh", Message: "Shared HTTP requires an authenticated mesh backend"}
	ns := r.Spec.Upstream.ServiceNamespace
	if ns == "" {
		ns = r.Namespace
	}
	if pin == "" || !sharedRegistration(ctx, c, r) {
		return pending, deleteHTTPRoute(ctx, c, r)
	}
	if err := ensureSharedNamespaceLinkerdInject(ctx, c, ns, true); err != nil {
		return pending, errors.Join(err, deleteHTTPRoute(ctx, c, r))
	}
	ready, err := sharedBackend(ctx, c, r, ns, pin)
	if err != nil || !ready || !routeNetworkReady(ctx, c, r) {
		return pending, errors.Join(err, deleteHTTPRoute(ctx, c, r))
	}
	// Envoy cannot accept a policy before its target exists. Until the
	// JWT policy is observed at this generation, publish no backend.
	if err := applyJWKSReferenceGrant(ctx, c, r); err != nil {
		return pending, errors.Join(err, deleteHTTPRoute(ctx, c, r))
	}
	if err := applySecurityPolicy(ctx, c, r); err != nil {
		return pending, errors.Join(err, deleteHTTPRoute(ctx, c, r))
	}
	policy := desiredSharedRouteSecurityPolicy(r)
	if err := c.Get(ctx, client.ObjectKeyFromObject(policy), policy); err != nil {
		return pending, errors.Join(err, deleteHTTPRoute(ctx, c, r))
	}
	accepted := meta.IsControlledBy(policy, r) && entryAccepted(policy, sharedGatewaySectN) && reflect.DeepEqual(policy.Object["spec"], desiredSharedRouteSecurityPolicy(r).Object["spec"])
	if !accepted {
		_, err := publishSharedRoute(ctx, c, GatewayRef{}, r, r.Spec.Upstream.Port, false)
		return pending, err
	}
	if err := applyReferenceGrant(ctx, c, r, ns, r.Spec.Upstream.ServiceName); err != nil {
		return pending, errors.Join(err, deleteHTTPRoute(ctx, c, r))
	}
	name, err := publishSharedRoute(ctx, c, GatewayRef{}, r, r.Spec.Upstream.Port, true)
	if err != nil {
		return pending, err
	}
	obj := new(unstructured.Unstructured)
	obj.SetGroupVersionKind(gatewayGVK.GroupVersion().WithKind("HTTPRoute"))
	if err = c.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: name}, obj); err != nil || !entryAccepted(obj, sharedGatewaySectN) {
		return pending, err
	}
	return ReconcileResult{Status: meta.ConditionTrue, Reason: ReasonReconciled, Message: "Shared gateway and JWT policy accepted", HTTPRouteName: name}, nil
}

// Reconstruct the route from its actual Application. A user-supplied SRR
// cannot switch the service, choose a different host or enable injection in
// another application's namespace.
func sharedRegistration(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry) bool {
	ref := meta.GetControllerOf(r)
	if r.UID == "" || r.DeletionTimestamp != nil || r.Spec.EntranceClass != srr.EntranceClassShared || r.Spec.RouteMode != srr.RouteModeGateway || ref == nil || ref.UID == "" || len(r.OwnerReferences) != 1 || ref.Kind != "Application" || ref.APIVersion != application.GroupVersion.String() || r.Labels[ManagedByLabel] != ManagedByValue {
		return false
	}
	var app application.Application
	if err := c.Get(ctx, client.ObjectKey{Name: ref.Name}, &app); err != nil || app.UID != ref.UID || app.DeletionTimestamp != nil || app.Spec.Namespace != r.Namespace || !gateway.IsOptedIn(&app) {
		return false
	}
	for i, e := range app.Spec.SharedEntrances {
		if gateway.ResourceNameForEntrance(app.Spec.Appid, e.Name) != r.Name || strings.TrimSpace(e.Host) == "" {
			continue
		}
		svc, err := gateway.ResolveSharedEntranceService(ctx, c, &app, e.Host)
		if err != nil {
			return false
		}
		expected, err := gateway.BuildSpecForEntrance(&app, e, i, len(app.Spec.SharedEntrances), svc, cluster.GetPlatformDomain(ctx), srr.EntranceClassShared)
		return err == nil && reflect.DeepEqual(expected, r.Spec)
	}
	return false
}

func sharedBackend(ctx context.Context, c client.Reader, r *srr.SharedRouteRegistry, ns string, pin types.UID) (bool, error) {
	var control, space core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: access.Namespace}, &control); err != nil {
		return false, err
	}
	if control.UID != pin || control.DeletionTimestamp != nil {
		return false, fmt.Errorf("shared gateway installation changed")
	}
	if err := c.Get(ctx, client.ObjectKey{Name: ns}, &space); err != nil {
		return false, err
	}
	if !sharedNamespace(&space) || space.DeletionTimestamp != nil || space.Annotations["linkerd.io/inject"] != "enabled" {
		return false, nil
	}
	var policies net.NetworkPolicyList
	if err := c.List(ctx, &policies, client.InNamespace(ns)); err != nil {
		return false, err
	}
	if err := projection.ValidateTransport(&policies, ns, space.UID, pin); err != nil {
		return false, err
	}
	var svc core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: r.Spec.Upstream.ServiceName}, &svc); err != nil {
		return false, err
	}
	if svc.Spec.Type != core.ServiceTypeClusterIP || svc.UID == "" || svc.DeletionTimestamp != nil || len(svc.Spec.Selector) == 0 || svc.Spec.PublishNotReadyAddresses {
		return false, nil
	}
	return meshedEndpoints(ctx, c, &svc, r.Spec.Upstream)
}

// Check every address, including terminating or not-yet-ready replicas. A
// selector alone cannot vouch for manually supplied EndpointSlices.
func meshedEndpoints(ctx context.Context, c client.Reader, svc *core.Service, upstream srr.UpstreamRef) (bool, error) {
	var pods core.PodList
	if err := c.List(ctx, &pods, client.InNamespace(svc.Namespace), client.MatchingLabels(svc.Spec.Selector)); err != nil {
		return false, err
	}
	if pods.Continue != "" || len(pods.Items) == 0 {
		return false, nil
	}
	byID := map[types.UID]*core.Pod{}
	for i := range pods.Items {
		p := &pods.Items[i]
		if !access.ReadySharedProxy(p, 0) {
			return false, nil
		}
		byID[p.UID] = p
	}
	var slices discovery.EndpointSliceList
	if err := c.List(ctx, &slices, client.InNamespace(svc.Namespace), client.MatchingLabels{discovery.LabelServiceName: svc.Name}); err != nil {
		return false, err
	}
	if slices.Continue != "" {
		return false, nil
	}
	ready := false
	for i := range slices.Items {
		s := &slices.Items[i]
		if !meta.IsControlledBy(s, svc) || s.DeletionTimestamp != nil {
			return false, nil
		}
		port := sharedEndpointPort(svc, upstream, s)
		for _, ep := range s.Endpoints {
			ref := ep.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.Namespace != svc.Namespace || len(ep.Addresses) == 0 {
				return false, nil
			}
			p := byID[ref.UID]
			if p == nil || p.Name != ref.Name {
				return false, nil
			}
			if p.Annotations["config.linkerd.io/skip-inbound-ports"] != "" && !access.ReadySharedProxy(p, port) {
				return false, nil
			}
			for _, addr := range ep.Addresses {
				match := addr != "" && p.Status.PodIP == addr
				for _, ip := range p.Status.PodIPs {
					match = match || addr != "" && ip.IP == addr
				}
				if !match {
					return false, nil
				}
			}
			if ep.Conditions.Ready == nil || !*ep.Conditions.Ready || ep.Conditions.Terminating != nil && *ep.Conditions.Terminating {
				return false, nil
			}
			ready = true
		}
	}
	return ready, nil
}

// EndpointSlice names refer to Service ports. The intercepted port can
// differ from the Service port and can vary between named-port replicas.
func sharedEndpointPort(svc *core.Service, upstream srr.UpstreamRef, slice *discovery.EndpointSlice) int32 {
	for _, sp := range svc.Spec.Ports {
		if sp.Protocol != core.ProtocolTCP || (upstream.Port > 0 && sp.Port != upstream.Port) ||
			(upstream.Port == 0 && (upstream.PortName == "" || sp.Name != upstream.PortName)) {
			continue
		}
		var port int32
		for _, ep := range slice.Ports {
			name := ""
			if ep.Name != nil {
				name = *ep.Name
			}
			if name != sp.Name || ep.Protocol != nil && *ep.Protocol != core.ProtocolTCP {
				continue
			}
			if port != 0 || ep.Port == nil || *ep.Port < 1 || *ep.Port > 65535 {
				return -1
			}
			port = *ep.Port
		}
		if port > 0 && (sp.TargetPort.IntVal == 0 || sp.TargetPort.IntVal == port) {
			return port
		}
	}
	return -1
}
