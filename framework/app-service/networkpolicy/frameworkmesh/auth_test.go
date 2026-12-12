package frameworkmesh

import (
	"reflect"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestVaultTOTPBindingGrant(t *testing.T) {
	const name = "auth-vault-totp-bind"
	want := routeObjects(AuthServer, name,
		[]any{httpMatch("POST", "/api/secondfactor/totp/identity/bind", "Exact", "")},
		[]any{serviceAccount(Namespace, "bfl-vault")})

	for _, mode := range []struct {
		name   string
		direct bool
	}{
		{"direct", true},
		{"legacy", false},
	} {
		t.Run(mode.name, func(t *testing.T) {
			f := Framework{DirectAuth: mode.direct, Phase: StrictAPI, Tenants: []Tenant{{Name: "alice"}, {Name: "bob"}}}
			objects, err := f.Objects()
			if err != nil {
				t.Fatal(err)
			}
			got := slices.DeleteFunc(objects, func(o unstructured.Unstructured) bool {
				return o.GetName() != name
			})
			if !mode.direct {
				if len(got) != 0 {
					t.Fatal("legacy installation gained a Vault binding grant", got)
				}
				return
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("unexpected Vault TOTP binding contract: %+v", got)
			}
		})
	}
}

func TestAuthMigrationPreservesExactEnrollment(t *testing.T) {
	if got, err := (LegacyAuth{}).Objects(); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if got, err := (LegacyAuth{Enforce: true}).Objects(); err != nil || len(got) != 1 || got[0].GetName() != AuthServer {
		t.Fatal(got, err)
	}
	policy := LegacyAuth{Enforce: true, ActivationTenants: []string{"bob", "alice"}, Grants: []AuthGrant{{Method: "GET", Path: "/api/vault", Vault: true}}}
	objects, err := policy.Objects()
	if err != nil {
		t.Fatal(err)
	}
	grants := map[string][]any{}
	routes := map[string]string{}
	targets := map[string]string{}
	for _, obj := range objects {
		if obj.GetNamespace() != Namespace {
			t.Fatal(obj.GetName())
		}
		switch obj.GetKind() {
		case "HTTPRoute":
			rules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
			match := rules[0].(map[string]any)["matches"].([]any)[0].(map[string]any)
			p := match["path"].(map[string]any)
			if p["type"] != "Exact" || match["method"] == nil {
				t.Fatal(match)
			}
			routes[obj.GetName()] = match["method"].(string) + " " + p["value"].(string)
		case "MeshTLSAuthentication":
			grants[obj.GetName()], _, _ = unstructured.NestedSlice(obj.Object, "spec", "identityRefs")
		case "AuthorizationPolicy":
			targets[obj.GetName()], _, _ = unstructured.NestedString(obj.Object, "spec", "targetRef", "name")
		}
	}
	if len(routes) != 9 || len(targets) != len(routes) || len(grants) != len(routes) || routes["auth-backend-verify"] != "GET /api/verify" {
		t.Fatal(routes, targets)
	}
	for name, path := range routes {
		want := []any{serviceAccount("user-system-alice", "bytetrade-sys-ops"), serviceAccount("user-system-bob", "bytetrade-sys-ops")}
		switch path {
		case "POST /api/reset/alice/password":
			want = want[:1]
		case "POST /api/reset/bob/password":
			want = want[1:]
		case "GET /api/vault":
			want = []any{serviceAccount(Namespace, "bfl-vault")}
		}
		if !reflect.DeepEqual(grants[name], want) || targets[name] != name {
			t.Fatal(path, grants[name], targets[name])
		}
	}
}

func TestInvalidAuthEnrollmentFailsBeforeWritingAnyGrant(t *testing.T) {
	for _, a := range []LegacyAuth{
		{ActivationTenants: []string{"alice"}},
		{Enforce: true, ActivationTenants: []string{"alice", "alice"}},
		{Enforce: true, ActivationTenants: []string{"*"}},
		{Enforce: true, Grants: []AuthGrant{{Method: "GET", Path: "/api/state"}}},
		{Enforce: true, Grants: []AuthGrant{{Method: "GET", Path: "/api/*", Vault: true}}},
		{Enforce: true, Grants: []AuthGrant{{Method: "ANY", Path: "/api/state", Vault: true}}},
		{Enforce: true, ActivationTenants: []string{"alice"}, Grants: []AuthGrant{{Method: "GET", Path: "/api/verify", Vault: true}}},
	} {
		if objects, err := a.Objects(); err == nil || len(objects) != 0 {
			t.Fatal(a, err)
		}
	}
}
