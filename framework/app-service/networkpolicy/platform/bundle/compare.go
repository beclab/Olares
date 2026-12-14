package bundle

import (
	"fmt"
	"reflect"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// CompareDesktop checks a single Desktop contribution in a rendered snapshot:
// the shared receiver, this tenant's mesh resources and its dedicated ingress.
// It neither attests to other routes on that port nor confirms data-plane
// enforcement. The complete listener must be reviewed before a cutover.
func (p SecretsPlan) CompareDesktop(mesh []unstructured.Unstructured, ingress []netv1.NetworkPolicy) error {
	if !p.binding.valid() {
		return fmt.Errorf("uninitialized secrets plan")
	}
	tenant := p.binding.Tenant
	name := "desktop-secrets-" + tenant
	index := map[string]*unstructured.Unstructured{}
	for i := range mesh {
		o := &mesh[i]
		kind := o.GetKind()
		expectedName, api := name, "policy.linkerd.io/v1alpha1"
		switch kind {
		case "Server":
			expectedName, api = "infisical-vault", "policy.linkerd.io/v1beta3"
		case "HTTPRoute":
			api = "gateway.networking.k8s.io/v1"
		case "MeshTLSAuthentication", "AuthorizationPolicy":
		default:
			return fmt.Errorf("unexpected mesh kind")
		}
		if o.GetName() != expectedName || o.GetNamespace() != "os-protected" || o.GetAPIVersion() != api || o.GetDeletionTimestamp() != nil || index[kind] != nil {
			return fmt.Errorf("unexpected desktop %s identity", kind)
		}
		index[kind] = o
	}
	specs := func(kind string, expected map[string]any) bool {
		return index[kind] != nil && reflect.DeepEqual(index[kind].Object["spec"], expected)
	}
	if !specs("Server", map[string]any{"port": int64(8080), "proxyProtocol": "HTTP/1", "accessPolicy": "deny", "podSelector": map[string]any{"matchLabels": map[string]any{"app": "infisical"}}}) {
		return fmt.Errorf("unexpected secrets listener")
	}
	if len(p.operations) == 0 {
		if len(index) != 1 || len(ingress) != 0 {
			return fmt.Errorf("residual desktop access")
		}
		return nil
	}
	ns := "user-space-" + tenant
	if !specs("MeshTLSAuthentication", map[string]any{"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "namespace": ns, "name": "system-frontend"}}}) ||
		!specs("AuthorizationPolicy", map[string]any{
			"targetRef":                  map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name},
			"requiredAuthenticationRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name}},
		}) {
		return fmt.Errorf("unexpected desktop identity or authorization")
	}
	if !p.matchesRoute(index["HTTPRoute"]) {
		return fmt.Errorf("unexpected or unaccepted desktop route")
	}
	if len(ingress) != 1 || ingress[0].Namespace != "os-protected" || ingress[0].Name != name || ingress[0].DeletionTimestamp != nil || !reflect.DeepEqual(ingress[0].Spec, desktopIngress(ns)) {
		return fmt.Errorf("unexpected desktop transport")
	}
	return nil
}

// HTTP matches are alternatives. Ignore their order, but require a one-to-one
// mapping and compare every constraint, including filters and identity headers.
func (p SecretsPlan) matchesRoute(route *unstructured.Unstructured) bool {
	if route == nil || route.GetGeneration() < 1 || !frameworkmesh.ServerRouteAccepted(route, "infisical-vault", false) {
		return false
	}
	spec, _ := route.Object["spec"].(map[string]any)
	rules, _ := spec["rules"].([]any)
	if len(spec) != 3 || len(rules) != 1 ||
		!reflect.DeepEqual(spec["hostnames"], []any{"infisical-service.os-protected"}) ||
		!reflect.DeepEqual(spec["parentRefs"], []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "infisical-vault"}}) {
		return false
	}
	rule, _ := rules[0].(map[string]any)
	matches, _ := rule["matches"].([]any)
	tenant := p.binding.Tenant
	filter := map[string]any{"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]any{"set": []any{map[string]any{"name": "X-Bfl-User", "value": tenant}}}}
	if len(rule) != 2 || len(matches) != len(p.operations) || !reflect.DeepEqual(rule["filters"], []any{filter}) {
		return false
	}
	peer := "system-frontend.user-space-" + tenant + ".serviceaccount.identity.os-mesh.cluster.local"
	seen := map[string]bool{}
	for _, raw := range matches {
		match, _ := raw.(map[string]any)
		path, _, _ := unstructured.NestedString(match, "path", "value")
		expected := map[string]any{
			"method": "POST", "path": map[string]any{"type": "Exact", "value": path},
			"queryParams": []any{map[string]any{"name": "workspace", "type": "Exact", "value": "settings"}},
			"headers":     []any{map[string]any{"name": "l5d-client-id", "type": "Exact", "value": peer}},
		}
		if seen[path] || len(p.operations[path]) == 0 || !reflect.DeepEqual(match, expected) {
			return false
		}
		seen[path] = true
	}
	return true
}

func desktopIngress(ns string) netv1.NetworkPolicySpec {
	selector := func(app string) meta.LabelSelector {
		return meta.LabelSelector{MatchLabels: map[string]string{"app": app, "linkerd.io/control-plane-ns": "os-mesh", "traffic.olares.io/platform-mesh": "true"}}
	}
	peer := selector("olares-app")
	tcp, port := core.ProtocolTCP, intstr.FromInt32(4143)
	return netv1.NetworkPolicySpec{
		PodSelector: selector("infisical"),
		PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		Ingress: []netv1.NetworkPolicyIngressRule{{
			From:  []netv1.NetworkPolicyPeer{{PodSelector: &peer, NamespaceSelector: &meta.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": ns}}}},
			Ports: []netv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}},
		}},
	}
}
