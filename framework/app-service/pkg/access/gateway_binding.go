package access

import (
	"context"
	"errors"
	"fmt"
	"maps"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
)

const (
	internalNamespace = "os-gateway"
	internalGateway   = "app-access-internal"
	internalListener  = "access"
	internalAccount   = "app-access-envoy"
	internalPort      = 8080
)

var (
	routeGVK   = schema.GroupVersionKind{Group: policyRouteGroup, Version: "v1", Kind: "HTTPRoute"}
	grantGVK   = schema.GroupVersionKind{Group: policyRouteGroup, Version: "v1beta1", Kind: "ReferenceGrant"}
	gatewayGVK = schema.GroupVersionKind{Group: policyRouteGroup, Version: "v1", Kind: "Gateway"}
)

func (b boundPolicy) gatewayPolicy() PolicySpec {
	p := b.policy
	p.Namespace = internalNamespace
	p.RouteMode = RouteModeDirect
	p.ServerPort = internalPort
	p.TargetSelector = internalSelector()
	return p
}

func internalSelector() map[string]string {
	return map[string]string{
		"gateway.envoyproxy.io/owning-gateway-name":      internalGateway,
		"gateway.envoyproxy.io/owning-gateway-namespace": internalNamespace,
		"app.kubernetes.io/component":                    "proxy",
		"app.kubernetes.io/managed-by":                   "envoy-gateway",
	}
}

func (b boundPolicy) host() string { return b.policy.ProjectionID + ".access.olares.internal" }

func (b boundPolicy) gatewayRoute() DesiredObject {
	host := b.host()
	svc := bindingRef(b.target, "service").Name
	port, _, _ := unstructured.NestedInt64(b.target, "service", "servicePort")
	return b.gatewayObject(routeGVK, PolicyNamespace, "edge", map[string]any{
		"parentRefs": []any{map[string]any{"group": policyRouteGroup, "kind": "Gateway", "namespace": internalNamespace, "name": internalGateway, "sectionName": internalListener}},
		"hostnames":  []any{host},
		"rules": []any{map[string]any{
			"matches": httpMatches(b.policy.Rules),
			"filters": []any{map[string]any{
				"type":                  "RequestHeaderModifier",
				"requestHeaderModifier": map[string]any{"remove": append(mesh.IdentityHeaders(), "x-caller-jwt")},
			}},
			"backendRefs": []any{map[string]any{"group": "", "kind": "Service", "namespace": b.policy.Namespace, "name": svc, "port": port, "weight": int64(1)}},
		}},
	})
}

func (b boundPolicy) referenceGrant() DesiredObject {
	return b.gatewayObject(grantGVK, b.policy.Namespace, "ref", map[string]any{
		"from": []any{map[string]any{"group": policyRouteGroup, "kind": "HTTPRoute", "namespace": PolicyNamespace}},
		"to":   []any{map[string]any{"group": "", "kind": "Service", "name": bindingRef(b.target, "service").Name}},
	})
}

func (b boundPolicy) gatewayObject(gvk schema.GroupVersionKind, ns, suffix string, spec map[string]any) DesiredObject {
	u := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	u.SetGroupVersionKind(gvk)
	u.SetNamespace(ns)
	u.SetName(b.policy.ProjectionID + "-" + suffix)
	u.SetLabels(map[string]string{ManagedByLabel: ManagedByAccessPolicy, PolicyNameLabel: projectionOwner(b.policy)})
	return DesiredObject{GVK: gvk, Namespace: ns, Name: u.GetName(), Object: u}
}

func (b boundPolicy) reconcileGateway(ctx context.Context, c client.Client) error {
	// The pilot only permits exact paths across both independent HTTP parsers.
	for _, r := range b.policy.Rules {
		if r.PathType != "" && r.PathType != PathTypeExact {
			return errors.Join(fmt.Errorf("internal gateway grants require exact paths"), b.withdrawGateway(ctx, c))
		}
	}
	readyErr := b.checkGateway(ctx, c)
	if readyErr != nil {
		return errors.Join(readyErr, b.withdrawGateway(ctx, c))
	}

	in, out, err := b.gatewayProjections()
	if err != nil {
		return err
	}
	// Apply default-deny and routes first. If readiness is lost, remove
	// both allows while retaining routes so controllers can reconverge.
	route, grant := b.gatewayRoute(), b.referenceGrant()
	if err := applyProjections(ctx, c, append(append(append([]DesiredObject{grant}, out[:3]...), in[1:3]...), route)); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	if err := b.gatewayRoutesReady(ctx, c, route, in, out); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	if err := b.stillActive(ctx, c); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	if err := applyProjections(ctx, c, []DesiredObject{out[3]}); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	// A's gateway ingress permission is the final write.
	if err := b.stillActive(ctx, c); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	if err := applyProjections(ctx, c, []DesiredObject{in[3]}); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	return nil
}

func buildHostProjections(p PolicySpec, host string) ([]DesiredObject, error) {
	plan, err := CompilePolicy(p, true)
	if err != nil {
		return nil, err
	}
	objs, err := BuildLinkerdObjects(plan, p)
	if err != nil {
		return nil, err
	}
	if err := unstructured.SetNestedStringSlice(objs[2].Object.Object, []string{host}, "spec", "hostnames"); err != nil {
		return nil, err
	}
	return objs, nil
}

func (b boundPolicy) withdrawAllows(ctx context.Context, c client.Client) error {
	var result error
	for _, p := range []PolicySpec{b.gatewayPolicy(), b.policy} {
		p.DesiredState = DesiredRevoked
		plan, err := CompilePolicy(p, true)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		for _, d := range deleteMarkers(plan, p) {
			if d.GVK.Kind == "AuthorizationPolicy" {
				result = errors.Join(result, applyProjections(ctx, c, []DesiredObject{d}))
			}
		}
	}
	return result
}

func (b boundPolicy) withdrawGateway(ctx context.Context, c client.Client) error {
	if err := b.withdrawAllows(ctx, c); err != nil {
		return err
	}
	route, grant := b.gatewayRoute(), b.referenceGrant()
	route.Delete, grant.Delete = true, true
	return errors.Join(applyProjections(ctx, c, []DesiredObject{route, grant}),
		reconcileProjectedPolicy(ctx, c, revoked(b.gatewayPolicy())), reconcileProjectedPolicy(ctx, c, revoked(b.policy)))
}

func revoked(p PolicySpec) PolicySpec { p.DesiredState = DesiredRevoked; return p }

func (b boundPolicy) checkGateway(ctx context.Context, c client.Client) error {
	ref := objectMap(b.scope, "gatewayRef")
	if value(ref, "name") != internalGateway || value(ref, "listenerName") != internalListener {
		return fmt.Errorf("grant does not use the reserved internal gateway")
	}
	gw, err := boundObject(ctx, c, internalNamespace, gatewayGVK, bindingRef(b.scope, "gatewayRef"))
	if err != nil {
		return err
	}
	spec, _, _ := unstructured.NestedSlice(gw.Object, "spec", "listeners")
	if len(spec) != 1 {
		return fmt.Errorf("internal gateway must have exactly one listener")
	}
	config, _ := spec[0].(map[string]any)
	portNumber, _, _ := unstructured.NestedInt64(config, "port")
	if value(config, "name") != internalListener || value(config, "protocol") != "HTTP" ||
		value(config, "hostname") != "*.access.olares.internal" || portNumber != 8080 ||
		value(config, "allowedRoutes", "namespaces", "from") != "Selector" ||
		value(config, "allowedRoutes", "namespaces", "selector", "matchLabels", "kubernetes.io/metadata.name") != PolicyNamespace ||
		value(gw.Object, "spec", "infrastructure", "parametersRef", "name") != internalGateway {
		return fmt.Errorf("internal gateway listener is not isolated")
	}
	conds, _, _ := unstructured.NestedSlice(gw.Object, "status", "conditions")
	if !currentCondition(conds, gw.GetGeneration(), "Programmed") {
		return fmt.Errorf("internal gateway is not programmed")
	}
	listeners, _, _ := unstructured.NestedSlice(gw.Object, "status", "listeners")
	var listenerReady bool
	for _, item := range listeners {
		l, _ := item.(map[string]any)
		conds, _, _ := unstructured.NestedSlice(l, "conditions")
		if value(l, "name") == internalListener && currentCondition(conds, gw.GetGeneration(), "Programmed") && currentCondition(conds, gw.GetGeneration(), "ResolvedRefs") {
			listenerReady = true
		}
	}
	if !listenerReady {
		return fmt.Errorf("internal gateway listener is not ready")
	}
	server := &unstructured.Unstructured{}
	server.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"})
	if err := c.Get(ctx, client.ObjectKey{Namespace: internalNamespace, Name: internalGateway + "-server"}, server); err != nil {
		return err
	}
	port, _, _ := unstructured.NestedInt64(server.Object, "spec", "port")
	selector, _, _ := unstructured.NestedStringMap(server.Object, "spec", "podSelector", "matchLabels")
	if port != internalPort || !maps.Equal(selector, internalSelector()) || value(server.Object, "spec", "proxyProtocol") != "HTTP/1" ||
		value(server.Object, "spec", "accessPolicy") != "deny" {
		return fmt.Errorf("internal gateway requires a default-deny HTTP Server")
	}
	if err := checkMeshService(ctx, c, internalNamespace, internalGateway, internalAccount, internalPort, internalPort); err != nil {
		return err
	}
	return b.checkTarget(ctx, c)
}

func (b boundPolicy) checkTarget(ctx context.Context, c client.Client) error {
	port, _, _ := unstructured.NestedInt64(b.target, "service", "servicePort")
	return checkMeshService(ctx, c, b.policy.Namespace, bindingRef(b.target, "service").Name, bindingRef(b.target, "serviceAccount").Name, int32(port), b.policy.ServerPort)
}

func checkMeshService(ctx context.Context, c client.Client, ns, svc, sa string, servicePort, targetPort int32) error {
	var service corev1.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: svc}, &service); err != nil {
		return err
	}
	for _, port := range service.Spec.Ports {
		if port.Port == servicePort && (port.Protocol == "" || port.Protocol == corev1.ProtocolTCP) {
			return mesh.CheckServiceEndpoints(ctx, c, &service, port, 0, func(pod *corev1.Pod, actualPort int32) error {
				if pod.Spec.ServiceAccountName != sa || actualPort != targetPort {
					return fmt.Errorf("endpoint differs from the approved ServiceAccount or TCP port")
				}
				return nil
			})
		}
	}
	return fmt.Errorf("missing approved Service port %s/%s:%d", ns, svc, servicePort)
}

func currentCondition(values []any, generation int64, kind string) bool {
	for _, item := range values {
		v, _ := item.(map[string]any)
		g, present, _ := unstructured.NestedInt64(v, "observedGeneration")
		if value(v, "type") == kind && value(v, "status") == "True" && present && g == generation {
			return true
		}
	}
	return false
}

func routeReady(ctx context.Context, c client.Client, d DesiredObject, group, kind, ns, name, section string) (bool, error) {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(routeGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: d.Namespace, Name: d.Name}, u); err != nil {
		return false, err
	}
	controller := "linkerd.io/policy-controller"
	if kind == "Gateway" {
		controller = "gateway.envoyproxy.io/gatewayclass-controller"
	} else if kind != "Server" {
		return false, fmt.Errorf("unsupported route parent %q", kind)
	}
	parents, _, _ := unstructured.NestedSlice(u.Object, "status", "parents")
	for _, item := range parents {
		p, _ := item.(map[string]any)
		ref := objectMap(p, "parentRef")
		if value(p, "controllerName") != controller ||
			value(ref, "group") != group || value(ref, "kind") != kind || value(ref, "name") != name || value(ref, "sectionName") != section {
			continue
		}
		parentNS := value(ref, "namespace")
		if parentNS == "" {
			parentNS = u.GetNamespace()
		}
		if parentNS != ns {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(p, "conditions")
		if currentCondition(conditions, u.GetGeneration(), "Accepted") &&
			(kind == "Server" || currentCondition(conditions, u.GetGeneration(), "ResolvedRefs")) {
			return true, nil
		}
	}
	return false, nil
}

func (b boundPolicy) gatewayRoutesReady(ctx context.Context, c client.Client, route DesiredObject, in, out []DesiredObject) error {
	for _, ref := range []struct {
		route                          DesiredObject
		group, kind, ns, name, section string
	}{
		{route, policyRouteGroup, "Gateway", internalNamespace, internalGateway, internalListener},
		{in[2], "policy.linkerd.io", "Server", internalNamespace, internalGateway + "-server", ""},
		{out[2], "policy.linkerd.io", "Server", b.policy.Namespace, out[0].Name, ""},
	} {
		ok, err := routeReady(ctx, c, ref.route, ref.group, ref.kind, ref.ns, ref.name, ref.section)
		if err != nil || !ok {
			return errors.Join(err, fmt.Errorf("route %s is not accepted for its current generation", ref.route.Name))
		}
	}
	return nil
}

func (b boundPolicy) gatewayProjections() ([]DesiredObject, []DesiredObject, error) {
	source := b.gatewayPolicy()
	// Share a deny Server across grants on this one reserved HTTP listener.
	source.ServerID = internalGateway
	target := b.policy
	target.GatewaySAName = internalAccount

	in, err := buildHostProjections(source, b.host())
	if err != nil {
		return nil, nil, err
	}
	out, err := buildHostProjections(target, b.host())
	if err != nil {
		return nil, nil, err
	}
	return in, out, nil
}
