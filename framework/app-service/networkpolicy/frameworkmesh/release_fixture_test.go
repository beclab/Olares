package frameworkmesh_test

import (
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/testfixture/active"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"testing"
)

func TestImportFrameworkPreservesIndependentTenantGrants(t *testing.T) {
	api := map[string]any{"strict": true, "tenants": []string{"alice", "bob"}, "userProvisioners": []string{"alice"}, "systemEnvWriterTenants": []string{"bob"}, "marketLifecycleTenants": []string{"bob"}}
	market := map[string]any{"prepare": true, "activate": true, "tenants": []string{"bob"}}
	f, err := frameworkmesh.ImportFramework(api, market)
	if err != nil {
		t.Fatal(err)
	}
	f.VaultPostOnly = true
	f.VaultClients = []string{"alice"}
	f.Files = frameworkmesh.FilesProfile{Enforce: true, Grants: []frameworkmesh.FilesGrant{{Method: "GET", Path: "/api/files", Callers: []frameworkmesh.Caller{{Namespace: "user-system-bob", Name: "bytetrade-sys-ops"}}}}}
	active.Load(f.Files)
	defer active.Load(nil)
	objects, err := f.Objects()
	if err != nil {
		t.Fatal(err)
	}
	grants := map[string]bool{}
	for _, obj := range objects {
		if obj.GetNamespace() != frameworkmesh.Namespace {
			t.Fatal(obj.GetNamespace())
		}
		if obj.GetKind() == "Server" {
			mode, _, _ := unstructured.NestedString(obj.Object, "spec", "accessPolicy")
			if mode != "deny" {
				t.Fatalf("open listener %s", obj.GetName())
			}
		}
		if obj.GetKind() == "AuthorizationPolicy" {
			grants[obj.GetName()] = true
		}
	}
	for _, name := range []string{"settings-user-create-alice", "market-lifecycle-bob", "settings-system-envs-save-bob", "market-provider-bob", "vault-rpc-existing-alice"} {
		if !grants[name] {
			t.Fatal("lost grant", name)
		}
	}
	for _, name := range []string{"settings-user-create-bob", "market-lifecycle-alice", "settings-system-envs-save-alice", "market-provider-alice", "vault-rpc-existing-bob"} {
		if grants[name] {
			t.Fatal("permission crossed tenants", name)
		}
	}
	market["tenants"] = []string{"alice"}
	if _, err := frameworkmesh.ImportFramework(api, market); err == nil {
		t.Fatal("writer outside Market read inventory")
	}
}
