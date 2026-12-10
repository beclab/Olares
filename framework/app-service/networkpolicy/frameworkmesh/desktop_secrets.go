package frameworkmesh

import "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

const DesktopSecretsPrefix = "desktop-secrets-"
const vaultServer = "infisical-vault"

// DesktopSecretsGrant matches the peer identity set by the inbound proxy before
// routing. The route authorization independently requires the same account.
func DesktopSecretsGrant(tenant string, permits func(string) bool) []unstructured.Unstructured {
	if !validTenant(tenant) {
		return nil
	}
	space := "user-space-" + tenant
	const account = "system-frontend"
	peer := account + "." + space + ".serviceaccount.identity.os-mesh.cluster.local"
	var matches []any
	for _, path := range []string{"/ListSecret", "/RetrieveSecret", "/CreateSecret", "/UpdateSecret", "/DeleteSecret"} {
		if !permits(path) {
			continue
		}
		match := httpMatch("POST", path, "Exact", "")
		match["headers"] = []any{map[string]any{"name": "l5d-client-id", "type": "Exact", "value": peer}}
		match["queryParams"] = []any{map[string]any{"name": "workspace", "type": "Exact", "value": "settings"}}
		matches = append(matches, match)
	}
	if len(matches) == 0 {
		return nil
	}
	objects := routeObjects(vaultServer, DesktopSecretsPrefix+tenant, matches, []any{serviceAccount(space, account)})
	route := objects[0].Object["spec"].(map[string]any)
	// v0.2.8 keeps the tenant alias in its HTTP authority after DNS resolution.
	route["hostnames"] = []any{"infisical-service.os-protected", "secret.user-system-" + tenant}
	rule := route["rules"].([]any)[0].(map[string]any)
	rule["filters"] = []any{map[string]any{"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]any{
		"set": []any{map[string]any{"name": "X-Bfl-User", "value": tenant}},
	}}}
	for i := range objects {
		objects[i].SetNamespace("os-protected")
	}
	return objects
}

// DesktopSecretsReceiver gates transport on the complete, accepted L7 contract.
func DesktopSecretsReceiver(tenant string, read func(kind, name string) (*unstructured.Unstructured, error)) bool {
	route, err := read("HTTPRoute", DesktopSecretsPrefix+tenant)
	if err != nil || route == nil {
		return false
	}
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if len(rules) != 1 {
		return false
	}
	rule, _ := rules[0].(map[string]any)
	matches, _, _ := unstructured.NestedSlice(rule, "matches")
	paths := map[string]bool{}
	for _, raw := range matches {
		m, _ := raw.(map[string]any)
		path, _, _ := unstructured.NestedString(m, "path", "value")
		paths[path] = true
	}
	objects := DesktopSecretsGrant(tenant, func(path string) bool { return paths[path] })
	if len(objects) == 0 {
		return false
	}
	server := listener(vaultServer)
	server.SetNamespace("os-protected")
	return checkReceiver(vaultServer, append(objects, server), read) == nil
}
