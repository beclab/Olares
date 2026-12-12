package frameworkmesh

import (
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestDesktopUserListUsesTheAuthenticatedTenant(t *testing.T) {
	for _, direct := range []bool{true, false} {
		f := Framework{DirectAuth: direct, Phase: StrictAPI, Tenants: []Tenant{{Name: "alice"}}}
		objects, err := f.AppObjects()
		if err != nil {
			t.Fatal(err)
		}
		// The additional tenant is enrolled from the live user-space rather
		// than waiting for changes to the installer inventory.
		tenants := []string{"alice"}
		if direct {
			bob, err := DirectTenantSettings("bob")
			if err != nil {
				t.Fatal(err)
			}
			objects = append(objects, bob...)
			tenants = append(tenants, "bob")
		}
		get := func(kind, name string) map[string]any {
			t.Helper()
			for _, o := range objects {
				if o.GetKind() == kind && o.GetName() == name && o.GetNamespace() == "os-framework" {
					return o.Object["spec"].(map[string]any)
				}
			}
			t.Fatalf("missing %s %s", kind, name)
			return nil
		}
		for _, tenant := range tenants {
			name := "users-" + tenant
			route := get("HTTPRoute", name)
			parents := []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "app-service-api"}}
			if !reflect.DeepEqual(route["parentRefs"], parents) {
				t.Fatalf("unexpected receiver for %s: %v", name, route["parentRefs"])
			}
			headerMatch := map[string]any{"name": "X-Bfl-User", "type": "Exact", "value": tenant}
			wantRule := map[string]any{}
			namespace, account := "user-system-"+tenant, "bytetrade-sys-ops"
			if direct {
				namespace, account = "user-space-"+tenant, "system-frontend"
				headerMatch = map[string]any{
					"name": "l5d-client-id", "type": "Exact",
					"value": "system-frontend.user-space-" + tenant + ".serviceaccount.identity.os-mesh.cluster.local",
				}
				wantRule["filters"] = []any{map[string]any{
					"type": "RequestHeaderModifier",
					"requestHeaderModifier": map[string]any{
						"set": []any{map[string]any{"name": "X-Bfl-User", "value": tenant}},
					},
				}}
			}
			wantRule["matches"] = []any{map[string]any{
				"method":  "GET",
				"path":    map[string]any{"type": "Exact", "value": "/app-service/v1/users"},
				"headers": []any{headerMatch},
			}}
			if !reflect.DeepEqual(route["rules"], []any{wantRule}) {
				t.Fatalf("unexpected direct=%t rules for %s: %v", direct, name, route["rules"])
			}
			authn := get("MeshTLSAuthentication", name)
			if !reflect.DeepEqual(authn, map[string]any{"identityRefs": []any{map[string]any{
				"kind": "ServiceAccount", "name": account, "namespace": namespace,
			}}}) {
				t.Fatalf("unexpected identities for %s: %v", name, authn)
			}
			policy := get("AuthorizationPolicy", name)
			wantPolicy := map[string]any{
				"targetRef": map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name},
				"requiredAuthenticationRefs": []any{map[string]any{
					"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name,
				}},
			}
			if !reflect.DeepEqual(policy, wantPolicy) {
				t.Fatalf("unexpected authorization for %s: %v", name, policy)
			}
			settings := get("HTTPRoute", "settings-apps-"+tenant)
			rules, _, err := unstructured.NestedSlice(settings, "rules")
			if err != nil || len(rules) != 1 {
				t.Fatalf("unexpected settings-apps rules: %v, %v", rules, err)
			}
			if _, found := rules[0].(map[string]any)["filters"]; found {
				t.Fatalf("settings-apps-%s unexpectedly rewrites request headers", tenant)
			}
		}
	}
}
