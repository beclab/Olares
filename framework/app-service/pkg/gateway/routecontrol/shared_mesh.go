package routecontrol

import (
	"context"
	"errors"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/cluster"
	gateway "github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	application "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A stale Ready condition must not leave an unverified HTTP backend attached.
func reconcileMeshedShared(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, pin types.UID) (ReconcileResult, error) {
	pending := ReconcileResult{Status: meta.ConditionFalse, Reason: "AwaitingMesh", Message: "Shared HTTP requires an authenticated mesh backend"}
	if pin == "" {
		return pending, deleteHTTPRoute(ctx, c, r)
	}
	obs := observeEntry(c)
	failed := func(err error) (ReconcileResult, error) {
		if retry := obs.retry(err); retry != nil {
			return ReconcileResult{Status: meta.ConditionUnknown}, retry
		}
		return pending, errors.Join(err, deleteHTTPRoute(ctx, c, r))
	}
	if err := verifySharedEntry(ctx, obs, r, pin); err != nil || obs.err != nil {
		return failed(err)
	}
	// Envoy cannot accept a policy before its target exists.
	if err := applySecurityPolicy(ctx, obs, r); err != nil {
		return failed(err)
	}
	policy := desiredSharedRouteSecurityPolicy(r)
	if err := obs.Get(ctx, client.ObjectKeyFromObject(policy), policy); err != nil {
		return failed(err)
	}
	accepted := meta.IsControlledBy(policy, r) && entryAccepted(policy, sharedGatewaySectN) && reflect.DeepEqual(policy.Object["spec"], desiredSharedRouteSecurityPolicy(r).Object["spec"])
	if !accepted {
		_, err := publishSharedRoute(ctx, c, GatewayRef{}, r, r.Spec.Upstream.Port, false)
		return pending, err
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
func sharedRegistration(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, app *application.Application) (*core.Service, error) {
	ref := meta.GetControllerOf(r)
	if r.UID == "" || r.DeletionTimestamp != nil || r.Spec.EntranceClass != srr.EntranceClassShared || r.Spec.RouteMode != srr.RouteModeGateway || ref == nil || ref.UID == "" || len(r.OwnerReferences) != 1 || ref.Kind != "Application" || ref.APIVersion != application.GroupVersion.String() || r.Labels[ManagedByLabel] != ManagedByValue {
		return nil, errors.New("unregistered shared route")
	}
	if app.Name != ref.Name || app.UID != ref.UID || app.DeletionTimestamp != nil || app.Spec.Namespace != r.Namespace || !gateway.IsOptedIn(app) {
		return nil, errors.New("unregistered shared route")
	}
	for i, e := range app.Spec.SharedEntrances {
		if gateway.ResourceNameForEntrance(app.Spec.Appid, e.Name) != r.Name || strings.TrimSpace(e.Host) == "" {
			continue
		}
		svc, err := gateway.ResolveSharedEntranceService(ctx, c, app, e.Host)
		if err != nil {
			return nil, err
		}
		expected, err := gateway.BuildSpecForEntrance(app, e, i, len(app.Spec.SharedEntrances), svc, cluster.GetPlatformDomain(ctx), srr.EntranceClassShared)
		if err == nil && reflect.DeepEqual(expected, r.Spec) {
			return svc, nil
		}
		break
	}
	return nil, errors.New("unregistered shared route")
}

// Check every address, including terminating or not-yet-ready replicas. A
// selector alone cannot vouch for manually supplied EndpointSlices.
func meshedEndpoints(ctx context.Context, c client.Reader, svc *core.Service, upstream srr.UpstreamRef, verify func(*core.Pod) error, onPort func(*core.Pod, int32) error) (bool, error) {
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
		if verify != nil {
			if err := verify(p); err != nil {
				return false, err
			}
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
		port, target := sharedEndpointPort(svc, upstream, s)
		if port < 1 && len(s.Endpoints) > 0 {
			return false, nil
		}
		for _, ep := range s.Endpoints {
			ref := ep.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.Namespace != svc.Namespace || len(ep.Addresses) == 0 {
				return false, nil
			}
			p := byID[ref.UID]
			if p == nil || p.Name != ref.Name {
				return false, nil
			}
			if target.Type == intstr.String {
				actual, err := access.ContainerPort(p.Spec.Containers, target)
				if err != nil || actual != port {
					return false, nil
				}
			}
			if !access.ReadySharedProxy(p, port) {
				return false, nil
			}
			if onPort != nil {
				if err := onPort(p, port); err != nil {
					return false, err
				}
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
func sharedEndpointPort(svc *core.Service, upstream srr.UpstreamRef, slice *discovery.EndpointSlice) (int32, intstr.IntOrString) {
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
				return -1, intstr.IntOrString{}
			}
			port = *ep.Port
		}
		if port > 0 && (sp.TargetPort.IntVal == 0 || sp.TargetPort.IntVal == port) {
			return port, sp.TargetPort
		}
	}
	return -1, intstr.IntOrString{}
}
