package networkpolicy

import (
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"slices"
	"testing"
)

func TestSharedSecretsListener(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		objects := frameworkmesh.InfisicalObjects(legacy)
		if err := frameworkmesh.ValidateInfisical(objects, legacy); err != nil {
			t.Fatal(err)
		}
		if err := frameworkmesh.ValidateInfisical(objects, !legacy); err == nil {
			t.Fatal("mixed direct and legacy receivers")
		}
		if legacy {
			grants := frameworkmesh.ActivationObjects("infisical-vault", "infisical-provider-secrets", "infisical-alice", nil, []map[string]string{{"namespace": "user-system-alice", "name": "bytetrade-sys-ops"}}, false)
			for i := range grants {
				grants[i].SetNamespace("os-protected")
			}
			objects = append(objects, grants...)
		}
		for _, tenant := range []string{"alice", "bob"} {
			objects = append(objects, frameworkmesh.DesktopSecretsGrant(tenant, func(p string) bool { return p == "/ListSecret" })...)
		}
		check := func(expected []string, reader bool) {
			t.Helper()
			var names []string
			for _, p := range LiveMeshPolicies("os-protected", objects, !legacy) {
				names = append(names, p.Name)
			}
			slices.Sort(names)
			slices.Sort(expected)
			if !slices.Equal(names, expected) || IntegrationSecretsReady(objects) != reader {
				t.Fatalf("legacy=%v got %v reader=%v", legacy, names, IntegrationSecretsReady(objects))
			}
		}
		check(nil, false)
		for i := range objects {
			o := &objects[i]
			if o.GetKind() != "HTTPRoute" {
				continue
			}
			o.SetGeneration(2)
			o.Object["status"] = map[string]any{"parents": []any{map[string]any{
				"controllerName": "linkerd.io/policy-controller", "parentRef": map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "infisical-vault"},
				"conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}},
			}}}
		}
		want := []string{"desktop-secrets-alice", "desktop-secrets-bob", "infisical-user-events"}
		if legacy {
			want = append(want, "infisical-alice")
		}
		check(want, true)
		for i := range objects {
			o := &objects[i]
			if o.GetKind() == "MeshTLSAuthentication" && o.GetName() == "infisical-user-events" {
				delete(o.Object, "spec")
			}
			if o.GetKind() == "HTTPRoute" && o.GetName() != "desktop-secrets-bob" && o.GetName() != "infisical-user-events" {
				o.SetGeneration(3)
			}
		}
		check([]string{"desktop-secrets-bob"}, false)
		objects[0].Object["spec"].(map[string]any)["accessPolicy"] = "audit"
		check(nil, false)
	}
}
