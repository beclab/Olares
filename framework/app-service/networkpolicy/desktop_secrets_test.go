package networkpolicy

import (
	"reflect"
	"slices"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	netv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestDesktopSecretsTransport(t *testing.T) {
	equal := func(want, got any) {
		t.Helper()
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("got %#v, want %#v", got, want)
		}
	}
	const ns = "os-protected"
	server := unstructured.Unstructured{Object: map[string]any{"apiVersion": "policy.linkerd.io/v1beta3", "kind": "Server", "metadata": map[string]any{"namespace": ns, "name": "infisical-vault"}, "spec": map[string]any{"port": int64(8080), "proxyProtocol": "HTTP/1", "accessPolicy": "deny", "podSelector": map[string]any{"matchLabels": map[string]any{"app": "infisical"}}}}}
	grants := func(tenant string, allowed ...string) []unstructured.Unstructured {
		objects := frameworkmesh.DesktopSecretsGrant(tenant, func(path string) bool { return slices.Contains(allowed, path) })
		equal(3, len(objects))
		route := &objects[0]
		route.SetGeneration(2)
		parent := map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "infisical-vault"}
		route.Object["status"] = map[string]any{"parents": []any{map[string]any{"controllerName": "linkerd.io/policy-controller", "parentRef": parent, "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}}}}}
		hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
		equal([]string{"infisical-service.os-protected", "secret.user-system-" + tenant}, hosts)
		rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
		rule := rules[0].(map[string]any)
		matches := rule["matches"].([]any)
		identity := "system-frontend.user-space-" + tenant + ".serviceaccount.identity.os-mesh.cluster.local"
		refs, _, _ := unstructured.NestedSlice(objects[1].Object, "spec", "identityRefs")
		equal([]any{map[string]any{"kind": "ServiceAccount", "namespace": "user-space-" + tenant, "name": "system-frontend"}}, refs)
		var paths []string
		for _, raw := range matches {
			m := raw.(map[string]any)
			path := m["path"].(map[string]any)
			equal("POST", m["method"])
			equal([]any{map[string]any{"type": "Exact", "name": "l5d-client-id", "value": identity}}, m["headers"])
			equal("Exact", path["type"])
			equal([]any{map[string]any{"type": "Exact", "name": "workspace", "value": "settings"}}, m["queryParams"])
			paths = append(paths, path["value"].(string))
		}
		slices.Sort(paths)
		equal(allowed, paths)
		equal([]any{map[string]any{"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]any{"set": []any{map[string]any{"name": "X-Bfl-User", "value": tenant}}}}}, rule["filters"])
		return objects
	}
	alice := grants("alice", "/CreateSecret", "/DeleteSecret", "/ListSecret", "/RetrieveSecret", "/UpdateSecret")
	bob := grants("bob", "/ListSecret", "/RetrieveSecret")
	build := func() []netv1.NetworkPolicy {
		return MeshPolicies(ns, slices.Concat([]unstructured.Unstructured{server}, alice, bob))
	}
	policies := build()
	equal(2, len(policies))
	for _, p := range policies {
		equal(1, len(p.Spec.Ingress))
		rule := p.Spec.Ingress[0]
		equal(1, len(rule.From))
		equal(1, len(rule.Ports))
		equal(4143, rule.Ports[0].Port.IntValue())
		equal("user-space-"+p.Labels[TenantSourceLabel], rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
		equal("olares-app", rule.From[0].PodSelector.MatchLabels["app"])
		equal("true", rule.From[0].PodSelector.MatchLabels["traffic.olares.io/platform-mesh"])
	}
	onlyBob := func() {
		t.Helper()
		policies := build()
		equal(1, len(policies))
		equal("bob", policies[0].Labels[TenantSourceLabel])
	}
	alice[0].SetGeneration(3)
	onlyBob()
	alice[0].SetGeneration(2)
	alice[1].Object["spec"] = bob[1].DeepCopy().Object["spec"]
	onlyBob()
	alice = nil
	onlyBob()
	server.Object["spec"].(map[string]any)["accessPolicy"] = "all-unauthenticated"
	equal(0, len(build()))
}
