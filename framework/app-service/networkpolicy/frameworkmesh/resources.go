package frameworkmesh

import (
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const policyGroup = "policy.linkerd.io"
const gatewayGroup = "gateway.networking.k8s.io"

func object(version, kind, name string, spec map[string]any) unstructured.Unstructured {
	return unstructured.Unstructured{Object: map[string]any{
		"apiVersion": version, "kind": kind,
		"metadata": map[string]any{"namespace": Namespace, "name": name},
		"spec":     spec,
	}}
}

func listener(name string) unstructured.Unstructured {
	l := rules.Receiver(name)
	labels := make(map[string]any, len(l.Selector))
	for k, v := range l.Selector {
		labels[k] = v
	}
	return server(name, int64(l.Port), labels)
}

// Keep one Linkerd route per exact operation. Independent caller grants can
// then be revoked without competing routes on the same Server.
func protectedCall(c rules.HTTPCall) []unstructured.Unstructured {
	ns, sa, _ := strings.Cut(c.Caller, "/")
	return ActivationObjects(c.Listener, c.RouteName(), c.Name, []any{httpMatch(c.Method, c.Path, c.PathType, "")},
		[]map[string]string{{"namespace": ns, "name": sa}}, true)
}
func protectedCalls(parent string) []unstructured.Unstructured {
	var out []unstructured.Unstructured
	for _, c := range rules.ProtectedCalls(parent) {
		objects := protectedCall(c)
		if objects[0].GetName() != c.Name {
			objects = objects[1:]
		}
		out = append(out, objects...)
	}
	return out
}

func server(name string, port int64, selector map[string]any) unstructured.Unstructured {
	return object(policyGroup+"/v1beta3", "Server", name, map[string]any{
		"accessPolicy": "deny", "proxyProtocol": "HTTP/1", "port": port,
		"podSelector": map[string]any{"matchLabels": selector},
	})
}

func httpMatch(method, path, pathType, tenant string) map[string]any {
	m := map[string]any{"path": map[string]any{"value": path, "type": pathType}}
	if method != "" {
		m["method"] = method
	}
	if tenant != "" {
		m["headers"] = []any{map[string]any{"name": "X-Bfl-User", "type": "Exact", "value": tenant}}
	}
	return m
}

func serviceAccount(namespace, name string) map[string]any {
	return map[string]any{"namespace": namespace, "name": name, "kind": "ServiceAccount"}
}

const desktopAccount = "system-frontend"

func desktopPeerIdentity(tenant string) string {
	return desktopAccount + ".user-space-" + tenant + ".serviceaccount.identity.os-mesh.cluster.local"
}

func setTenantHeader(tenant string) map[string]any {
	return map[string]any{"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]any{
		"set": []any{map[string]any{"name": "X-Bfl-User", "value": tenant}},
	}}
}

func routeObjects(parent, name string, matches, identities []any) []unstructured.Unstructured {
	return []unstructured.Unstructured{
		object(gatewayGroup+"/v1", "HTTPRoute", name, map[string]any{
			"parentRefs": []any{map[string]any{"group": policyGroup, "kind": "Server", "name": parent}},
			"rules":      []any{map[string]any{"matches": matches}},
		}),
		object(policyGroup+"/v1alpha1", "MeshTLSAuthentication", name, map[string]any{"identityRefs": identities}),
		object(policyGroup+"/v1alpha1", "AuthorizationPolicy", name, map[string]any{
			"targetRef":                  map[string]any{"group": gatewayGroup, "kind": "HTTPRoute", "name": name},
			"requiredAuthenticationRefs": []any{map[string]any{"group": policyGroup, "kind": "MeshTLSAuthentication", "name": name}},
		}),
	}
}

// ActivationObjects gives the framework binding sole ownership of shared routes.
// Each tenant's binding owns only the authentications and grants for its accounts.
func ActivationObjects(parent, route, grant string, matches []any, accounts []map[string]string, publishRoute bool) []unstructured.Unstructured {
	var identities []any
	for _, account := range accounts {
		identities = append(identities, serviceAccount(account["namespace"], account["name"]))
	}
	objects := routeObjects(parent, grant, matches, identities)
	objects[0].SetName(route)
	objects[2].Object["spec"].(map[string]any)["targetRef"].(map[string]any)["name"] = route
	var result []unstructured.Unstructured
	if publishRoute {
		result = append(result, objects[0])
	}
	if len(identities) > 0 {
		result = append(result, objects[1:]...)
	}
	return result
}
