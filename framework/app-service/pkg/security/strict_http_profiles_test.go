package security

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestActivationProfileKeepsBothAuthHopsScoped(t *testing.T) {
	const proxy = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/activation-mesh.yaml"
	const backend = "../../../authelia/.olares/config/cluster/deploy/auth_backend_http_mesh.yaml"

	tenant, err := renderMeshManifestsInNamespace(t, "user-space-alice", false, map[string]any{
		"meshSystemServerImage": "beclab/system-server@sha256:" + strings.Repeat("a", 64),
		"bfl": map[string]any{
			"username":          "alice",
			"authProxyHTTPMesh": map[string]any{"enforce": true, "activationProfile": true},
			"providerHTTPMesh":  map[string]any{"enforce": true},
			"vaultRPCPostOnly":  true,
		},
	}, proxy)
	if err != nil {
		t.Fatal(err)
	}
	global, err := renderMeshManifestsInNamespace(t, "os-framework", false, map[string]any{
		"authBackendHTTPMesh": map[string]any{"enforce": true, "activationTenants": []any{"alice", "bob"}},
	}, backend)
	if err != nil {
		t.Fatal(err)
	}
	checkExactAuthGrant(t, tenant, "activation-login", "systemserver-existing-9091", "GET", "/api/verify",
		"envoy-os-gateway-app-gateway-f5ccc039", "os-gateway")
	reset := "/api/reset/alice/password"
	checkExactAuthGrant(t, tenant, profileRuleName("auth-proxy-http-", "POST "+reset), "systemserver-existing-9091",
		"POST", reset, "system-frontend", "user-space-alice")
	checkExactAuthGrant(t, tenant, "activation-password", "systemserver-existing-28080",
		"POST", reset, "bytetrade-controller", "user-space-alice")
	checkExactAuthGrant(t, global, profileRuleName("auth-backend-http-", "POST "+reset), "auth-backend-http",
		"POST", reset, "bytetrade-sys-ops", "user-system-alice")
	checkExactAuthGrant(t, global, profileRuleName("auth-backend-http-", "POST /api/reset/bob/password"), "auth-backend-http",
		"POST", "/api/reset/bob/password", "bytetrade-sys-ops", "user-system-bob")

	if tenant["AuthorizationPolicy/activation-provider"] != nil ||
		tenant["MeshTLSAuthentication/activation-provider"] != nil {
		t.Fatal("strict provider retained a wildcard authorization")
	}
	for _, tc := range []struct {
		docs   map[string]map[string]any
		prefix string
		want   int
	}{{tenant, "auth-proxy-http-", 6}, {global, "auth-backend-http-", 7}} {
		n := 0
		for k, doc := range tc.docs {
			if !strings.HasPrefix(k, "HTTPRoute/"+tc.prefix) {
				continue
			}
			n++
			match := doc["spec"].(map[string]any)["rules"].([]any)[0].(map[string]any)["matches"].([]any)[0].(map[string]any)
			if match["method"] == nil || match["path"].(map[string]any)["type"] != "Exact" {
				t.Fatalf("unexpected prefix or methodless grant: %v", match)
			}
		}
		if n != tc.want {
			t.Fatalf("expected %d declared non-verify routes, got %d", tc.want, n)
		}
	}
}

func profileRuleName(prefix, match string) string {
	return fmt.Sprintf("%s%x", prefix, sha256.Sum256([]byte(match)))[:len(prefix)+24]
}

func TestStrictMarketProviderReadUsesRegisteredTenantReference(t *testing.T) {
	const chart = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/activation-mesh.yaml"
	const path = "/app-store/api/v2/market/data"
	const provider = "user-space-alice/market"
	caller := map[string]any{"namespace": "user-space-alice", "name": "system-frontend"}
	grant := map[string]any{"provider": provider, "method": "GET", "path": path, "callers": []any{caller}}
	render := func(grant map[string]any) (map[string]map[string]any, error) {
		return renderMeshManifestsInNamespace(t, "user-space-alice", false, map[string]any{
			"meshSystemServerImage": "beclab/system-server@sha256:" + strings.Repeat("a", 64),
			"bfl": map[string]any{"username": "alice", "providerHTTPMesh": map[string]any{
				"enforce": true, "grants": []any{grant},
			}},
		}, chart)
	}
	docs, err := render(grant)
	if err != nil {
		t.Fatal(err)
	}
	name := profileRuleName("systemserver-provider-", provider+" GET "+path)
	rule := docs["HTTPRoute/"+name]["spec"].(map[string]any)["rules"]
	want := []any{map[string]any{"matches": []any{map[string]any{
		"method":  "GET",
		"path":    map[string]any{"type": "Exact", "value": path},
		"headers": []any{map[string]any{"name": "X-Provider-Proxy", "type": "Exact", "value": "ref:v1/" + provider}},
	}}}}
	if !reflect.DeepEqual(rule, want) || docs["AuthorizationPolicy/"+name] == nil ||
		docs["AuthorizationPolicy/activation-provider"] != nil {
		t.Fatalf("Market read is not bound exclusively to its canonical route: %v", rule)
	}
	caller["name"] = "*"
	if _, err := render(grant); err == nil {
		t.Fatal("Market Provider accepted an unregistered wildcard caller")
	}
}
