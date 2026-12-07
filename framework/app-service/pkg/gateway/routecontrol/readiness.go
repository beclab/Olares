package routecontrol

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
)

const ReasonAwaitingDataPlane = "AwaitingDataPlane"

const entryGatewayServiceAccount = "app-gateway-proxy"

var entryMeshService = srrv1alpha1.UpstreamRef{ServiceName: "app-gateway-l4-mtls", Port: 8443}

// servingReadiness distinguishes resources accepted by Kubernetes from an
// observed, programmed listener with meshed backend endpoints.
func servingReadiness(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry, routeName string) error {
	gatewayObject := &unstructured.Unstructured{}
	gatewayObject.SetGroupVersionKind(gatewayGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: gw.gatewayNamespace(), Name: gw.gatewayName()}, gatewayObject); err != nil {
		return err
	}
	conditions, _, _ := unstructured.NestedSlice(gatewayObject.Object, "status", "conditions")
	if !conditionReady(conditions, gatewayObject.GetGeneration(), "Programmed") {
		return fmt.Errorf("gateway is not programmed for its current generation")
	}
	if !gatewayListenerReady(gatewayObject, l4MTLSGatewaySectN) {
		return fmt.Errorf("entry mTLS listener is not programmed")
	}
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(ctx, client.ObjectKey{Namespace: srr.Namespace, Name: routeName}, route); err != nil {
		return err
	}
	if !entryParentReady(route, gw) {
		return fmt.Errorf("HTTPRoute not accepted on the entry mTLS listener for its current generation")
	}
	if needsL4Authz(srr) {
		parents, _, err := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
		if err != nil || !reflect.DeepEqual(parents, parentRefsForSRR(gw, srr)) {
			return fmt.Errorf("protected HTTPRoute must only attach to Entry mTLS")
		}
	}

	if isSystemDesktopRoute(srr) && srrAuthMode(srr) != gateway.AuthModeExtAuth {
		return fmt.Errorf("Desktop Entry requires external authorization")
	}
	if srrAuthMode(srr) != gateway.AuthModeNone {
		policy, err := acceptedGatewayPolicy(ctx, c, securityPolicyGVK, srr.Namespace, securityPolicyName(srr), gw, l4MTLSGatewaySectN)
		if err != nil {
			return err
		}
		if needsL4Authz(srr) {
			desired := desiredApplicationExtAuthSecurityPolicy(srr)
			if desired == nil || !reflect.DeepEqual(policy.Object["spec"], desired.Object["spec"]) {
				return fmt.Errorf("Entry does not enforce the expected external authorization")
			}
		}
	}
	validation := schema.GroupVersionKind{Group: "gateway.envoyproxy.io", Version: "v1alpha1", Kind: "ClientTrafficPolicy"}
	if _, err := acceptedGatewayPolicy(ctx, c, validation, gw.gatewayNamespace(), "app-gateway-l4-entry-mtls", gw, l4MTLSGatewaySectN); err != nil {
		return err
	}

	if needsL4Authz(srr) {
		if !gatewayListenerReady(gatewayObject, l4AuthzSection) {
			return fmt.Errorf("L4 authorization listener is not programmed")
		}
		if _, err := acceptedGatewayPolicy(ctx, c, validation, gw.gatewayNamespace(), "app-gateway-l4-authz-mtls", gw, l4AuthzSection); err != nil {
			return err
		}
		check := l4AuthzRoute(srr)
		if err := c.Get(ctx, client.ObjectKeyFromObject(check), check); err != nil {
			return err
		}
		if !entryParentReadyForSection(check, gw, l4AuthzSection) {
			return fmt.Errorf("authorization route is not accepted for its current generation")
		}
		expected, err := desiredL4AuthzRoute(gw, srr)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(check.Object["spec"], expected.Object["spec"]) {
			return fmt.Errorf("authorization route does not enforce the registered entrance tenant and backend")
		}
		service := entryMeshService
		service.Port = l4AuthzPort
		if err := meshedReadyEndpoints(ctx, c, gw.gatewayNamespace(), service); err != nil {
			return err
		}
	}

	backendNS := srr.Spec.Upstream.ServiceNamespace
	if backendNS == "" {
		backendNS = srr.Namespace
	}
	if err := meshedReadyEndpoints(ctx, c, gw.gatewayNamespace(), entryMeshService); err != nil {
		return err
	}
	return httpRouteMeshDependenciesReady(ctx, c, backendNS, srr)
}

func gatewayListenerReady(gateway *unstructured.Unstructured, section string) bool {
	listeners, _, _ := unstructured.NestedSlice(gateway.Object, "status", "listeners")
	for _, raw := range listeners {
		listener, _ := raw.(map[string]any)
		conditions, _, _ := unstructured.NestedSlice(listener, "conditions")
		if listener["name"] == section &&
			conditionReady(conditions, gateway.GetGeneration(), "Programmed") &&
			conditionReady(conditions, gateway.GetGeneration(), "ResolvedRefs") {
			return true
		}
	}
	return false
}

// The tenant frontend's published alias is the authoritative install contract.
func usesDirectTenantAuth(ctx context.Context, c client.Reader, space string) (bool, error) {
	var alias corev1.Service
	err := c.Get(ctx, client.ObjectKey{Namespace: space, Name: "authelia-backend-svc"}, &alias)
	if err != nil {
		return false, client.IgnoreNotFound(err)
	}
	return catalog.DirectTenantAuthAlias(&alias)
}

// Check the receiving mesh policy before publishing a protected entrance.
func httpRouteMeshDependenciesReady(ctx context.Context, c client.Client, backendNS string, srr *srrv1alpha1.SharedRouteRegistry) error {
	var ns corev1.Namespace
	err := c.Get(ctx, client.ObjectKey{Name: backendNS}, &ns)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if mesh.HTTPMeshNamespaceInboundPolicy(&ns) == "deny" && !needsL4Authz(srr) {
		return fmt.Errorf("a default-deny application backend requires tenant authorization at Entry")
	}
	if err := meshedReadyEndpoints(ctx, c, backendNS, srr.Spec.Upstream); err != nil {
		return err
	}
	wizard := gateway.IsSystemWizardRoute(srr)
	if !wizard && !isSystemLoginRoute(srr) && (!isApplicationSRR(srr) || srrAuthMode(srr) == gateway.AuthModeNone) {
		return nil
	}
	authNS := autheliaNSForSRR(srr)
	if authNS == "" {
		return fmt.Errorf("Authelia ExtAuth has no bound user namespace")
	}
	if !wizard && !isSystemLoginRoute(srr) {
		return meshedReadyEndpoints(ctx, c, EntryVerifyNamespace, srrv1alpha1.UpstreamRef{ServiceName: EntryVerifyService, Port: EntryVerifyPort})
	}
	ref := srrv1alpha1.UpstreamRef{ServiceName: AutheliaBackendServiceName, Port: AutheliaBackendPort}
	direct, err := usesDirectTenantAuth(ctx, c, srr.Namespace)
	if err != nil {
		return err
	}
	if direct {
		return checkMeshEndpoints(ctx, c, EntryVerifyNamespace, ref, false, srr.Namespace)
	}
	if err := checkMeshEndpoints(ctx, c, authNS, ref, wizard, ""); err != nil {
		return fmt.Errorf("Authelia proxy: %w", err)
	}
	if err := checkMeshEndpoints(ctx, c, "os-framework", ref, false, authNS); err != nil {
		return fmt.Errorf("Authelia server: %w", err)
	}
	return nil
}

func acceptedGatewayPolicy(ctx context.Context, c client.Client, gvk schema.GroupVersionKind, ns, name string, gw GatewayRef, section string) (*unstructured.Unstructured, error) {
	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(gvk)
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, policy); err != nil {
		return nil, err
	}
	if !policy.GetDeletionTimestamp().IsZero() {
		return nil, fmt.Errorf("%s %s is being deleted", gvk.Kind, name)
	}
	if gvk.Kind == "ClientTrafficPolicy" && !validEntryClientPolicy(policy, gw, section) {
		return nil, fmt.Errorf("ClientTrafficPolicy %s does not enforce the expected Entry client identity", name)
	}
	ancestors, _, _ := unstructured.NestedSlice(policy.Object, "status", "ancestors")
	for _, raw := range ancestors {
		ancestor, _ := raw.(map[string]any)
		ref, _, _ := unstructured.NestedMap(ancestor, "ancestorRef")
		if ancestor["controllerName"] != "gateway.envoyproxy.io/gatewayclass-controller" || ref["name"] != gw.gatewayName() ||
			(ref["sectionName"] != nil && ref["sectionName"] != section) {
			continue
		}
		n, _, _ := unstructured.NestedString(ref, "namespace")
		if n == "" {
			n = ns
		}
		if n != gw.gatewayNamespace() {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(ancestor, "conditions")
		if conditionReady(conditions, policy.GetGeneration(), "Accepted") {
			return policy, nil
		}
	}
	return nil, fmt.Errorf("%s %s has no accepted status for this gateway", gvk.Kind, name)
}

func validEntryClientPolicy(policy *unstructured.Unstructured, gw GatewayRef, section string) bool {
	ref, _, _ := unstructured.NestedMap(policy.Object, "spec", "targetRef")
	if ref["group"] != "gateway.networking.k8s.io" || ref["kind"] != "Gateway" ||
		ref["name"] != gw.gatewayName() || ref["sectionName"] != section {
		return false
	}
	headers, _, _ := unstructured.NestedMap(policy.Object, "spec", "headers", "earlyRequestHeaders")
	if !validEntryIdentityHeaders(headers) {
		return false
	}
	validation, _, _ := unstructured.NestedMap(policy.Object, "spec", "tls", "clientValidation")
	if validation["mode"] != "RequireAndVerify" {
		return false
	}
	cas, _, _ := unstructured.NestedSlice(validation, "caCertificateRefs")
	names, _, _ := unstructured.NestedMap(validation, "subjectAltNames")
	dnsNames, _, _ := unstructured.NestedSlice(names, "dnsNames")
	if len(cas) != 1 || len(names) != 1 || len(dnsNames) != 1 {
		return false
	}
	ca, _ := cas[0].(map[string]any)
	dns, _ := dnsNames[0].(map[string]any)
	return ca["kind"] == "Secret" && ca["name"] == "olares-l4-agw-mtls" &&
		(ca["group"] == nil || ca["group"] == "") &&
		(ca["namespace"] == nil || ca["namespace"] == gw.gatewayNamespace()) &&
		dns["type"] == "Exact" && dns["value"] == "l4-bfl-proxy.entry.client"
}

func entryParentReady(route *unstructured.Unstructured, gw GatewayRef) bool {
	return entryParentReadyForSection(route, gw, l4MTLSGatewaySectN)
}

func entryParentReadyForSection(route *unstructured.Unstructured, gw GatewayRef, section string) bool {
	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	for _, raw := range parents {
		parent, _ := raw.(map[string]any)
		ref, _, _ := unstructured.NestedMap(parent, "parentRef")
		if parent["controllerName"] != "gateway.envoyproxy.io/gatewayclass-controller" ||
			ref["name"] != gw.gatewayName() || ref["sectionName"] != section {
			continue
		}
		ns, _, _ := unstructured.NestedString(ref, "namespace")
		if ns == "" {
			ns = route.GetNamespace()
		}
		if ns != gw.gatewayNamespace() {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(parent, "conditions")
		if conditionReady(conditions, route.GetGeneration(), "Accepted") &&
			conditionReady(conditions, route.GetGeneration(), "ResolvedRefs") {
			return true
		}
	}
	return false
}

func conditionReady(conditions []any, generation int64, kind string) bool {
	for _, raw := range conditions {
		cond, _ := raw.(map[string]any)
		observed, present, _ := unstructured.NestedInt64(cond, "observedGeneration")
		if present && observed == generation && cond["type"] == kind && cond["status"] == "True" {
			return true
		}
	}
	return false
}

func meshedReadyEndpoints(ctx context.Context, c client.Client, ns string, upstream srrv1alpha1.UpstreamRef) error {
	return checkMeshEndpoints(ctx, c, ns, upstream, false, "")
}

func checkMeshEndpoints(ctx context.Context, c client.Client, ns string, upstream srrv1alpha1.UpstreamRef, requireAuthContext bool, authCallerNamespace string) error {
	serviceName := upstream.ServiceName
	var service corev1.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: serviceName}, &service); err != nil {
		return err
	}
	if service.UID == "" || len(service.Spec.Selector) == 0 {
		return fmt.Errorf("%s/%s lacks an owned, selector-backed Service", ns, serviceName)
	}
	if serviceName == EntryVerifyService && (ns != EntryVerifyNamespace || service.Spec.Type != corev1.ServiceTypeClusterIP ||
		!reflect.DeepEqual(service.Spec.Selector, map[string]string{"app": AutheliaBackendServiceName}) || len(service.Spec.Ports) != 1 ||
		service.Spec.Ports[0].Port != EntryVerifyPort || service.Spec.Ports[0].TargetPort.IntValue() != int(EntryVerifyPort)) {
		return fmt.Errorf("unexpected verification Service or port")
	}
	port, err := resolveServicePort(&service, upstream)
	if err != nil {
		return err
	}
	var boundPort corev1.ServicePort
	for _, servicePort := range service.Spec.Ports {
		if servicePort.Port == port && (servicePort.Protocol == "" || servicePort.Protocol == corev1.ProtocolTCP) {
			boundPort = servicePort
			break
		}
	}
	var entryPort int32
	if ns == defaultGatewayNS && serviceName == entryMeshService.ServiceName {
		entryPort = upstream.Port
	}
	selector := labels.SelectorFromSet(service.Spec.Selector)
	var endpointSlices discoveryv1.EndpointSliceList
	if err := c.List(ctx, &endpointSlices, client.InNamespace(ns), client.MatchingLabels{discoveryv1.LabelServiceName: serviceName}); err != nil {
		return err
	}
	found := false
	for _, sl := range endpointSlices.Items {
		if owner := metav1.GetControllerOf(&sl); owner == nil || owner.Kind != "Service" ||
			owner.Name != service.Name || owner.UID != service.UID {
			return fmt.Errorf("%s/%s has an EndpointSlice with an unexpected owner", ns, serviceName)
		}
		for _, endpoint := range sl.Endpoints {
			if endpoint.Conditions.Ready != nil && !*endpoint.Conditions.Ready {
				continue
			}
			targetPort := interceptedHTTPPort(sl.Ports, boundPort.Name, entryPort)
			if targetPort == 0 {
				return fmt.Errorf("%s/%s has a serving endpoint without an intercepted HTTP target port", ns, serviceName)
			}
			ref := endpoint.TargetRef
			if endpoint.Conditions.Ready == nil || ref == nil || ref.Kind != "Pod" || ref.UID == "" || (ref.Namespace != "" && ref.Namespace != ns) {
				return fmt.Errorf("%s/%s has an endpoint without a bound Pod", ns, serviceName)
			}
			var pod corev1.Pod
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: ref.Name}, &pod); err != nil {
				return err
			}
			if pod.Labels["linkerd.io/control-plane-ns"] != mesh.LinkerdNamespace || pod.Spec.HostNetwork || pod.UID != ref.UID || !selector.Matches(labels.Set(pod.Labels)) || !pod.DeletionTimestamp.IsZero() ||
				mesh.CheckHTTPMeshInterception(&pod) != nil || !mesh.LinkerdProxyReady(&pod) ||
				!mesh.HasHTTPMeshInit(&pod) {
				return fmt.Errorf("%s/%s has a serving endpoint without an enforced Linkerd mesh posture", ns, serviceName)
			}
			if !serviceTargetMatches(boundPort, &pod, targetPort) {
				return fmt.Errorf("%s/%s endpoint port is outside the Service target", ns, serviceName)
			}
			if err := endpointInboundPolicyReady(ctx, c, &pod, serviceName, targetPort, authCallerNamespace); err != nil {
				return fmt.Errorf("%s/%s has a serving endpoint without an enforced Linkerd mesh posture: %w", ns, serviceName, err)
			}
			if requireAuthContext && pod.Annotations["traffic.olares.io/auth-proxy-context-version"] != "1" {
				return fmt.Errorf("%s/%s has a serving endpoint without the tenant Auth proxy configuration", ns, serviceName)
			}
			if len(endpoint.Addresses) == 0 {
				return fmt.Errorf("%s/%s has a serving endpoint without an address", ns, serviceName)
			}
			for _, address := range endpoint.Addresses {
				if address != pod.Status.PodIP && !slices.Contains(pod.Status.PodIPs, corev1.PodIP{IP: address}) {
					return fmt.Errorf("%s/%s has a serving endpoint address outside its bound Pod", ns, serviceName)
				}
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%s/%s has no ready mesh endpoints", ns, serviceName)
	}
	return nil
}

// A receiver grant uses the Service targetPort. A stale EndpointSlice or
// a reused port name must not make a different listener appear reachable.
func serviceTargetMatches(port corev1.ServicePort, pod *corev1.Pod, target int32) bool {
	dst := port.TargetPort
	if dst == (intstr.IntOrString{}) {
		return target == port.Port
	}
	if dst.Type == intstr.Int {
		return dst.IntVal == target
	}
	return target > 0 && catalog.PodWorkloadTCPPort(pod, dst.StrVal) == target
}

// Default-deny Auth listeners require an explicit Server on the resolved
// endpoint port. Service port aliases and the nonce listener do not qualify.
func endpointInboundPolicyReady(ctx context.Context, c client.Client, pod *corev1.Pod, serviceName string, targetPort int32, authCallerNamespace string) error {
	policy := pod.Annotations[mesh.LinkerdDefaultInboundPolicyAnnotation]
	if !mesh.ProxyHasInboundPolicy(pod, policy) {
		return fmt.Errorf("proxy policy does not match the Pod annotation")
	}
	if serviceName == EntryVerifyService {
		if policy != "deny" || targetPort != EntryVerifyPort || pod.Namespace != EntryVerifyNamespace ||
			pod.Labels["app"] != AutheliaBackendServiceName || (pod.Spec.ServiceAccountName != "os-internal" && pod.Spec.ServiceAccountName != AutheliaBackendServiceName) {
			return fmt.Errorf("invalid verification listener identity or inbound policy")
		}
		key := client.ObjectKey{Namespace: pod.Namespace, Name: EntryVerifyService}
		server := &unstructured.Unstructured{}
		server.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"})
		if err := c.Get(ctx, key, server); err != nil {
			return err
		}
		spec, _, _ := unstructured.NestedMap(server.Object, "spec")
		expected := map[string]any{"accessPolicy": "deny", "port": int64(EntryVerifyPort), "proxyProtocol": "HTTP/1",
			"podSelector": map[string]any{"matchLabels": map[string]any{"app": AutheliaBackendServiceName}}}
		if !server.GetDeletionTimestamp().IsZero() || !reflect.DeepEqual(spec, expected) {
			return fmt.Errorf("verification port lacks the expected deny Server")
		}
		identities, err := acceptedAuthRouteIdentities(ctx, c, key, EntryVerifyService, frameworkmesh.EntryVerifyMatches(), true)
		if err != nil {
			return err
		}
		if len(identities) == 1 {
			ref, _ := identities[0].(map[string]any)
			if matchesAuthSA(ref, entryGatewayServiceAccount, defaultGatewayNS) {
				return nil
			}
		}
		return fmt.Errorf("verification route must authorize only the App Gateway identity")
	}
	if serviceName == AutheliaBackendServiceName && strings.HasPrefix(authCallerNamespace, "user-space-") {
		if policy != "deny" || targetPort != AutheliaBackendPort || pod.Namespace != EntryVerifyNamespace || pod.Labels["app"] != AutheliaBackendServiceName ||
			(pod.Spec.ServiceAccountName != "os-internal" && pod.Spec.ServiceAccountName != AutheliaBackendServiceName) {
			return fmt.Errorf("tenant Auth requires its enrolled receiver")
		}
		return frameworkmesh.CheckTenantAuth(strings.TrimPrefix(authCallerNamespace, "user-space-"), func(kind, name string) (*unstructured.Unstructured, error) {
			obj := &unstructured.Unstructured{}
			gvr, err := frameworkmesh.Resource(kind)
			if err != nil {
				return nil, err
			}
			obj.SetGroupVersionKind(gvr.GroupVersion().WithKind(kind))
			err = c.Get(ctx, client.ObjectKey{Namespace: EntryVerifyNamespace, Name: name}, obj)
			return obj, err
		})
	}
	if policy == mesh.InboundPolicyClusterAuthenticated {
		if pod.Namespace == "os-framework" && pod.Labels["traffic.olares.io/auth-backend-http"] == "strict" {
			return fmt.Errorf("strict Auth backend must retain its default-deny proxy")
		}
		return nil
	}
	if policy == "deny" && serviceName != AutheliaBackendServiceName {
		var ns corev1.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: pod.Namespace}, &ns); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		if mesh.HTTPMeshNamespaceInboundPolicy(&ns) == "deny" {
			return strictGatewayBackendReady(ctx, c, pod, targetPort)
		}
	}
	if policy != "deny" || serviceName != AutheliaBackendServiceName || targetPort != AutheliaBackendPort {
		return fmt.Errorf("unsupported inbound policy %q for target port %d", policy, targetPort)
	}
	app := pod.Labels["app"]
	backend := pod.Namespace == "os-framework" && app == "authelia-backend"
	if !backend && (!strings.HasPrefix(pod.Namespace, "user-system-") || app != "systemserver") {
		return fmt.Errorf("unexpected Pod for the Auth listener")
	}
	server := &unstructured.Unstructured{}
	server.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"})
	key := client.ObjectKey{Namespace: pod.Namespace, Name: fmt.Sprintf("systemserver-existing-%d", targetPort)}
	if backend {
		key.Name = "auth-backend-http"
	}
	if err := c.Get(ctx, key, server); err != nil {
		return fmt.Errorf("get Linkerd Server %s: %w", key, err)
	}
	access, _, _ := unstructured.NestedString(server.Object, "spec", "accessPolicy")
	protocol, _, _ := unstructured.NestedString(server.Object, "spec", "proxyProtocol")
	selector, _, _ := unstructured.NestedMap(server.Object, "spec", "podSelector")
	port, _, _ := unstructured.NestedInt64(server.Object, "spec", "port")
	exact := server.GetLabels()["traffic.olares.io/auth-proxy-http"] == "strict"
	if !server.GetDeletionTimestamp().IsZero() || port != int64(targetPort) ||
		!reflect.DeepEqual(selector, map[string]any{"matchLabels": map[string]any{"app": app}}) ||
		(access != "deny" && (backend || exact || access != mesh.InboundPolicyClusterAuthenticated)) {
		return fmt.Errorf("Linkerd Server %s does not enforce the expected Auth policy on port %d", key, targetPort)
	}
	if access == "deny" {
		if protocol != "HTTP/1" {
			return fmt.Errorf("Linkerd Server %s must use HTTP/1 for Auth", key)
		}
		if backend {
			if err := strictAuthBackendPolicyReady(ctx, c, key, authCallerNamespace); err != nil {
				return err
			}
		} else if err := strictAuthProxyPolicyReady(ctx, c, key, exact); err != nil {
			return err
		}
	}
	for _, containers := range [][]corev1.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for _, container := range containers {
			for _, p := range container.Ports {
				if p.ContainerPort == targetPort && (p.Protocol == "" || p.Protocol == corev1.ProtocolTCP) {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("Linkerd Server %s targets an undeclared TCP port %d", key, targetPort)
}

// strictGatewayBackendReady accepts only a declared grant for the Entry
// gateway identity on the Server selecting this backend Pod and port.
func strictGatewayBackendReady(ctx context.Context, c client.Client, pod *corev1.Pod, targetPort int32) error {
	list := func(version, kind string) (*unstructured.UnstructuredList, error) {
		objects := &unstructured.UnstructuredList{}
		objects.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: version, Kind: kind + "List"})
		return objects, c.List(ctx, objects, client.InNamespace(pod.Namespace))
	}
	servers, err := list("v1beta3", "Server")
	if err != nil {
		return err
	}
	var serverName string
	for _, server := range servers.Items {
		rawSelector, _, _ := unstructured.NestedMap(server.Object, "spec", "podSelector")
		var podSelector metav1.LabelSelector
		if rawSelector == nil || runtime.DefaultUnstructuredConverter.FromUnstructured(rawSelector, &podSelector) != nil {
			continue
		}
		selector, err := metav1.LabelSelectorAsSelector(&podSelector)
		if err != nil || !selector.Matches(labels.Set(pod.Labels)) || !serverSelectsPort(&server, pod, targetPort) {
			continue
		}
		access, specified, err := unstructured.NestedString(server.Object, "spec", "accessPolicy")
		if serverName != "" || err != nil || (specified && access != "deny") || !server.GetDeletionTimestamp().IsZero() {
			return fmt.Errorf("backend port %d does not have a unique default-deny Linkerd Server", targetPort)
		}
		serverName = server.GetName()
	}
	if serverName == "" {
		return fmt.Errorf("no default-deny Linkerd Server selects backend port %d", targetPort)
	}
	policies, err := list("v1alpha1", "AuthorizationPolicy")
	if err != nil {
		return err
	}
	target := map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": serverName}
	for _, policy := range policies.Items {
		ref, _, _ := unstructured.NestedMap(policy.Object, "spec", "targetRef")
		if !reflect.DeepEqual(ref, target) || !policy.GetDeletionTimestamp().IsZero() {
			continue
		}
		refs, _, _ := unstructured.NestedSlice(policy.Object, "spec", "requiredAuthenticationRefs")
		if len(refs) != 1 {
			continue
		}
		authRef, _ := refs[0].(map[string]any)
		name, _ := authRef["name"].(string)
		if name == "" || authRef["group"] != "policy.linkerd.io" || authRef["kind"] != "MeshTLSAuthentication" ||
			(authRef["namespace"] != nil && authRef["namespace"] != pod.Namespace) {
			continue
		}
		authn := &unstructured.Unstructured{}
		authn.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "MeshTLSAuthentication"})
		if err := c.Get(ctx, client.ObjectKey{Namespace: pod.Namespace, Name: name}, authn); err != nil {
			if client.IgnoreNotFound(err) != nil {
				return err
			}
			continue
		}
		identities, _, _ := unstructured.NestedSlice(authn.Object, "spec", "identityRefs")
		wildcards, _, _ := unstructured.NestedSlice(authn.Object, "spec", "identities")
		if len(identities) == 1 && len(wildcards) == 0 && authn.GetDeletionTimestamp().IsZero() {
			identity, _ := identities[0].(map[string]any)
			if matchesAuthSA(identity, entryGatewayServiceAccount, defaultGatewayNS) {
				return nil
			}
		}
	}
	return fmt.Errorf("backend port %d lacks an explicit Entry gateway mTLS grant", targetPort)
}

func serverSelectsPort(server *unstructured.Unstructured, pod *corev1.Pod, targetPort int32) bool {
	port, _, _ := unstructured.NestedFieldNoCopy(server.Object, "spec", "port")
	switch value := port.(type) {
	case int64:
		return value == int64(targetPort)
	case string:
		for _, container := range pod.Spec.Containers {
			for _, port := range container.Ports {
				if port.Name == value && port.ContainerPort == targetPort && (port.Protocol == "" || port.Protocol == corev1.ProtocolTCP) {
					return true
				}
			}
		}
	}
	return false
}

// A strict listener is available only when its own Linkerd route was accepted
// and the gateway's credential is attached to that route.
func strictAuthProxyPolicyReady(ctx context.Context, c client.Client, server client.ObjectKey, exact bool) error {
	matches := []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/api"}}}
	if exact {
		matches = canonicalAuthVerifyMatches(frameworkmesh.GatewayVerifyMethods()...)
	}
	identities, err := acceptedAuthRouteIdentities(ctx, c, server, "activation-login", matches, exact)
	if err != nil {
		return err
	}
	space := "user-space-" + strings.TrimPrefix(server.Namespace, "user-system-")
	expected := map[string]string{
		entryGatewayServiceAccount: defaultGatewayNS,
		"bfl-login":                space, "system-frontend": space, "bfl-wizard": space,
	}
	if exact {
		expected = map[string]string{entryGatewayServiceAccount: defaultGatewayNS}
	}
	if len(identities) != len(expected) {
		return fmt.Errorf("tenant Auth route has unexpected mTLS identities on Server %s", server)
	}
	for _, raw := range identities {
		ref, ok := raw.(map[string]any)
		name, _ := ref["name"].(string)
		if !ok || expected[name] == "" || !matchesAuthSA(ref, name, expected[name]) {
			return fmt.Errorf("tenant Auth route has unexpected mTLS identities on Server %s", server)
		}
		delete(expected, name)
	}
	return nil
}

func strictAuthBackendPolicyReady(ctx context.Context, c client.Client, server client.ObjectKey, callerNamespace string) error {
	identities, err := acceptedAuthRouteIdentities(ctx, c, server, "auth-backend-verify", canonicalAuthVerifyMatches("GET"), true)
	if err != nil {
		return err
	}
	callerFound := callerNamespace == ""
	namespaces := make(map[string]bool, len(identities))
	for _, raw := range identities {
		ref, ok := raw.(map[string]any)
		ns, _ := ref["namespace"].(string)
		vault := matchesAuthSA(ref, "bfl-vault", "os-framework")
		tenant := strings.HasPrefix(ns, "user-system-") && ns != "user-system-" &&
			len(validation.IsDNS1123Label(ns)) == 0 && matchesAuthSA(ref, "bytetrade-sys-ops", ns)
		if !ok || namespaces[ns] || (!vault && !tenant) {
			return fmt.Errorf("Auth backend verification has unexpected mTLS identities")
		}
		namespaces[ns] = true
		callerFound = callerFound || (tenant && ns == callerNamespace)
	}
	if !callerFound {
		return fmt.Errorf("Auth backend verification has no grant for the tenant proxy")
	}
	return nil
}

func canonicalAuthVerifyMatches(methods ...string) []any {
	var matches []any
	for _, method := range methods {
		matches = append(matches, map[string]any{"path": map[string]any{"type": "Exact", "value": AutheliaVerifyPath}, "method": method})
	}
	return matches
}

func matchesAuthSA(ref map[string]any, name, namespace string) bool {
	return ref["kind"] == "ServiceAccount" && ref["name"] == name && ref["namespace"] == namespace &&
		(ref["group"] == nil || ref["group"] == "")
}

func acceptedAuthRouteIdentities(ctx context.Context, c client.Client, server client.ObjectKey,
	routeName string, matches []any, exact bool) ([]any, error) {
	get := func(group, version, kind string) (*unstructured.Unstructured, error) {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(schema.GroupVersionKind{Group: group, Version: version, Kind: kind})
		key := client.ObjectKey{Namespace: server.Namespace, Name: routeName}
		if err := c.Get(ctx, key, obj); err != nil {
			return nil, fmt.Errorf("get Linkerd %s %s: %w", kind, key, err)
		}
		if obj.GetDeletionTimestamp() != nil {
			return nil, fmt.Errorf("Linkerd %s %s is being deleted", kind, key)
		}
		return obj, nil
	}
	route, err := get("gateway.networking.k8s.io", "v1", "HTTPRoute")
	if err != nil {
		return nil, err
	}
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if !reflect.DeepEqual(rules, []any{map[string]any{"matches": matches}}) {
		return nil, fmt.Errorf("Linkerd Auth route does not cover the expected API on Server %s", server)
	}
	if exact || server.Name == EntryVerifyService {
		refs, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
		if len(refs) != 1 {
			return nil, fmt.Errorf("Linkerd Auth route must attach to exactly one Server")
		}
		ref, _ := refs[0].(map[string]any)
		if !authRouteParentMatches(ref, server) || ref["port"] != nil || ref["sectionName"] != nil {
			return nil, fmt.Errorf("Linkerd Auth route is attached to an unexpected target")
		}
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	accepted := false
	for _, raw := range parents {
		parent, ok := raw.(map[string]any)
		if !ok || parent["controllerName"] != "linkerd.io/policy-controller" {
			continue
		}
		ref, _, _ := unstructured.NestedMap(parent, "parentRef")
		if !authRouteParentMatches(ref, server) {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(parent, "conditions")
		for _, raw := range conditions {
			condition, ok := raw.(map[string]any)
			if ok && condition["type"] == "Accepted" && condition["status"] == "True" &&
				(condition["observedGeneration"] == nil || condition["observedGeneration"] == route.GetGeneration()) {
				accepted = true
				break
			}
		}
	}
	if !accepted {
		return nil, fmt.Errorf("Linkerd has not accepted the tenant Auth route on Server %s", server)
	}
	policy, err := get("policy.linkerd.io", "v1alpha1", "AuthorizationPolicy")
	if err != nil {
		return nil, err
	}
	target, _, _ := unstructured.NestedMap(policy.Object, "spec", "targetRef")
	refs, _, _ := unstructured.NestedSlice(policy.Object, "spec", "requiredAuthenticationRefs")
	if !reflect.DeepEqual(target, map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": routeName}) ||
		!reflect.DeepEqual(refs, []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": routeName}}) {
		return nil, fmt.Errorf("tenant Auth route lacks the expected mTLS authorization on Server %s", server)
	}
	authn, err := get("policy.linkerd.io", "v1alpha1", "MeshTLSAuthentication")
	if err != nil {
		return nil, err
	}
	identities, _, _ := unstructured.NestedSlice(authn.Object, "spec", "identityRefs")
	wildcards, _, _ := unstructured.NestedSlice(authn.Object, "spec", "identities")
	if len(wildcards) != 0 || len(identities) == 0 {
		return nil, fmt.Errorf("Auth route has no explicit mTLS identities on Server %s", server)
	}
	return identities, nil
}

func hasInterceptedHTTPPort(ports []discoveryv1.EndpointPort, portName string, entryPort int32) bool {
	return interceptedHTTPPort(ports, portName, entryPort) != 0
}

func interceptedHTTPPort(ports []discoveryv1.EndpointPort, portName string, entryPort int32) int32 {
	for _, port := range ports {
		if ptr.Deref(port.Name, "") != portName || ptr.Deref(port.Protocol, corev1.ProtocolTCP) != corev1.ProtocolTCP || port.Port == nil {
			continue
		}
		if entryPort != 0 {
			if *port.Port == entryPort {
				return entryPort
			}
			return 0
		}
		if catalog.IsWorkloadTCPPort(*port.Port) {
			return *port.Port
		}
		return 0
	}
	return 0
}

// Forwarding headers are trusted only from the Entry mTLS peer. Do not erase
// that verified edge context and replace the browser IP with a mesh Pod IP.
func entryIdentityHeaderSettings() map[string]any {
	return map[string]any{
		"remove":        []any{"x-bfl-user", "x-caller-user", "x-caller-appid", "x-olares-caller-jwt", "remote-user", "remote-groups", "remote-name", "remote-email", "remote-access-token", "authelia-nonce"},
		"removeOnMatch": []any{map[string]any{"type": "Prefix", "value": "remote-"}, map[string]any{"type": "Prefix", "value": "authelia-"}},
	}
}

// The CRD declares removal names as a set. Compare semantics rather than list
// order, while rejecting additions that could recreate an unverified identity.
func validEntryIdentityHeaders(headers map[string]any) bool {
	if len(headers) != 2 {
		return false
	}
	want := entryIdentityHeaderSettings()
	removed, ok := headers["remove"].([]any)
	if !ok || len(removed) != len(want["remove"].([]any)) {
		return false
	}
	seen := map[string]bool{}
	for _, value := range removed {
		name, ok := value.(string)
		if !ok {
			return false
		}
		seen[strings.ToLower(name)] = true
	}
	for _, value := range want["remove"].([]any) {
		if !seen[value.(string)] {
			return false
		}
	}
	patterns, ok := headers["removeOnMatch"].([]any)
	if !ok || len(patterns) != 2 {
		return false
	}
	matched := map[string]bool{}
	for _, value := range patterns {
		p, ok := value.(map[string]any)
		if !ok || len(p) != 2 || p["type"] != "Prefix" {
			return false
		}
		prefix, ok := p["value"].(string)
		if !ok {
			return false
		}
		matched[prefix] = true
	}
	return matched["remote-"] && matched["authelia-"]
}

func authRouteParentMatches(ref map[string]any, server client.ObjectKey) bool {
	return ref["group"] == "policy.linkerd.io" && ref["kind"] == "Server" && ref["name"] == server.Name &&
		(ref["namespace"] == nil || ref["namespace"] == server.Namespace)
}
