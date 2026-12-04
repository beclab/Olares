package security

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy"
)

func TestActivationProfileKeepsBothAuthHopsScoped(t *testing.T) {
	const proxy = "../../../system-server/.olares/config/user/helm-charts/systemserver/templates/activation-mesh.yaml"

	tenant, err := renderMeshManifestsInNamespace(t, "user-space-alice", false, map[string]any{
		"bfl": map[string]any{"username": "alice"},
	}, proxy)
	if err != nil {
		t.Fatal(err)
	}
	global, err := authControllerDocs(t, frameworkmesh.LegacyAuth{Enforce: true, ActivationTenants: []string{"alice", "bob"}})
	if err != nil {
		t.Fatal(err)
	}
	checkExactAuthGrant(t, tenant, "activation-login", "systemserver-existing-9091", "GET", "/api/verify",
		"app-gateway-proxy", "os-gateway")
	reset := "/api/reset/alice/password"
	checkExactAuthGrant(t, tenant, profileRuleName("auth-proxy-http-", "POST "+reset), "systemserver-existing-9091",
		"POST", reset, "system-frontend", "user-space-alice")
	checkExactAuthGrant(t, tenant, "activation-password", "systemserver-existing-28080",
		"POST", reset, "bytetrade-controller", "user-space-alice")
	checkExactAuthGrant(t, global, profileRuleName("auth-backend-http-", "POST "+reset), "auth-backend-http",
		"POST", reset, "bytetrade-sys-ops", "user-system-alice")
	checkExactAuthGrant(t, global, profileRuleName("auth-backend-http-", "POST /api/reset/bob/password"), "auth-backend-http",
		"POST", "/api/reset/bob/password", "bytetrade-sys-ops", "user-system-bob")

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
	const path = "/app-store/api/v2/market/data"
	const provider = "user-space-alice/market"
	objects, err := trafficpolicy.Objects("activation-mesh", trafficpolicy.Inputs{Namespace: "user-space-alice", Tenant: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	docs := map[string]map[string]any{}
	for _, o := range objects {
		docs[o.GetKind()+"/"+o.GetName()] = o.Object
	}
	guard := docs["HTTPRoute/activation-provider"]["metadata"].(map[string]any)
	if labels, _ := guard["labels"].(map[string]any); labels["traffic.olares.io/provider-http"] != "strict" {
		t.Fatal("strict receiver lost its launcher readiness guard")
	}
	name := profileRuleName("systemserver-provider-", provider+" GET "+path)
	rule := docs["HTTPRoute/"+name]["spec"].(map[string]any)["rules"]
	want := []any{map[string]any{"matches": []any{map[string]any{
		"method":  "GET",
		"path":    map[string]any{"type": "Exact", "value": path},
		"headers": []any{map[string]any{"name": "X-Provider-Proxy", "type": "Exact", "value": "ref:v1/" + provider}},
	}}}}
	if !reflect.DeepEqual(rule, want) || docs["AuthorizationPolicy/"+name] == nil ||
		docs["AuthorizationPolicy/activation-provider"] != nil || docs["MeshTLSAuthentication/activation-provider"] != nil {
		t.Fatalf("Market read is not bound exclusively to its canonical route: %v", rule)
	}
	wantCaller := []any{map[string]any{"kind": "ServiceAccount", "name": "system-frontend", "namespace": "user-space-alice"}}
	if !reflect.DeepEqual(docs["MeshTLSAuthentication/"+name]["spec"], map[string]any{"identityRefs": wantCaller}) {
		t.Fatal("Market read must be bound to the tenant desktop")
	}
}
