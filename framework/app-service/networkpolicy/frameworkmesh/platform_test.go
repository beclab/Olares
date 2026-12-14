package frameworkmesh

import (
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestImportFrameworkPreservesIndependentTenantGrants(t *testing.T) {
	api := map[string]any{"strict": true, "tenants": []string{"alice", "bob"}, "userProvisioners": []string{"alice"}, "systemEnvWriterTenants": []string{"bob"}, "marketLifecycleTenants": []string{"bob"}}
	market := map[string]any{"prepare": true, "activate": true, "tenants": []string{"bob"}}
	f, err := ImportFramework(api, market)
	if err != nil {
		t.Fatal(err)
	}
	f.VaultPostOnly = true
	f.VaultClients = []string{"alice"}
	f.Files = FilesProfile{Enforce: true, Grants: []FilesGrant{{Method: "GET", Path: "/api/files", Callers: []Caller{{Namespace: "user-system-bob", Name: "bytetrade-sys-ops"}}}}}
	objects, err := f.Objects()
	if err != nil {
		t.Fatal(err)
	}
	grants := map[string]bool{}
	for _, obj := range objects {
		if obj.GetNamespace() != Namespace {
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
	if _, err := ImportFramework(api, market); err == nil {
		t.Fatal("writer outside Market read inventory")
	}
}

func TestFrameworkRejectsAmbiguousEnrollment(t *testing.T) {
	for _, f := range []Framework{
		{Phase: "unknown", Tenants: []Tenant{{Name: "alice"}}},
		{Phase: Prepared},
		{Phase: Prepared, Tenants: []Tenant{{Name: "alice"}, {Name: "alice"}}},
		{Phase: StrictAPI, Tenants: []Tenant{{Name: "alice", MarketReader: true, MarketWriter: true}}},
		{Phase: StrictAPI, Tenants: []Tenant{{Name: "alice"}}, VaultClients: []string{"wrong/name"}},
	} {
		if _, err := f.Objects(); err == nil {
			t.Fatal("accepted invalid framework inventory")
		}
	}
	for _, g := range []FilesGrant{
		{Method: "POST", Path: "/", Callers: []Caller{{Name: "sa", Namespace: "ns"}}},
		{Method: "GET", Path: "/api", Callers: []Caller{{Name: "sa"}}},
		{Method: "GET", Path: "/api", Callers: []Caller{{Name: "sa", Namespace: "ns"}, {Name: "sa", Namespace: "ns"}}},
	} {
		if _, err := (FilesProfile{Enforce: true, Grants: []FilesGrant{g}}).Objects(); err == nil {
			t.Fatal("accepted invalid Files grant")
		}
	}
	for _, object := range TAPRObjects(false) {
		if object.GetNamespace() != "os-platform" {
			t.Fatalf("TAPR policy %s outside platform namespace", object.GetName())
		}
		if object.GetName() == "tapr-request-info" && object.GetKind() == "MeshTLSAuthentication" {
			refs, _, _ := unstructured.NestedSlice(object.Object, "spec", "identityRefs")
			if len(refs) != 1 || refs[0].(map[string]any)["name"] != "app-service-runtime" || refs[0].(map[string]any)["namespace"] != Namespace {
				t.Fatal("unexpected TAPR caller", refs)
			}
		}
	}
}

func TestDirectMarketHasOnlyTheDedicatedInstaller(t *testing.T) {
	f := Framework{Phase: StrictMarket, DirectAuth: true, Tenants: []Tenant{{Name: "alice", MarketReader: true}}}
	items, err := f.MarketObjects()
	if err != nil {
		t.Fatal(err)
	}
	for i := range items {
		o := items[i]
		if o.GetKind() == "MeshTLSAuthentication" && o.GetName() == "market-chart-read" {
			refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "identityRefs")
			if len(refs) != 1 || refs[0].(map[string]any)["name"] != "app-service-runtime" || refs[0].(map[string]any)["namespace"] != Namespace {
				t.Fatal("unexpected Chart reader", refs)
			}
			return
		}
	}
	t.Fatal("missing installer authentication")
}

func TestRecreatedAndDemotedUsersLoseEnrolledPermissions(t *testing.T) {
	f := Framework{Phase: StrictMarket, Tenants: []Tenant{
		{Name: "alice", UserUID: "alice-old", Provisioner: true, MarketReader: true, MarketWriter: true},
		{Name: "bob", UserUID: "bob-id", Provisioner: true},
	}, VaultClients: []string{"alice"}}
	for _, users := range []map[string]Principal{
		{"alice": {UID: "alice-new", Role: "owner"}, "bob": {UID: "bob-id", Role: "normal"}},
		{"alice": {}, "bob": {UID: "bob-id", Role: "normal"}},
		{"bob": {UID: "bob-id", Role: "normal"}},
		{},
	} {
		objects, err := f.LiveObjects(users)
		if err != nil {
			t.Fatal(err)
		}
		foundServer, foundBob := false, false
		for _, o := range objects {
			name := o.GetName()
			if strings.HasSuffix(name, "-alice") || name == "settings-user-create-bob" {
				t.Fatal("stale permission", name)
			}
			if name == "app-service-api" && o.GetKind() == "Server" {
				foundServer = true
			}
			if name == "user-apps-bob" && o.GetKind() == "AuthorizationPolicy" {
				foundBob = true
			}
		}
		if !foundServer || foundBob != (users["bob"].UID != "") {
			t.Fatal("unexpected static listener or tenant read scope", foundServer, foundBob)
		}
	}
	_, err := (Framework{Phase: StrictMarket, Tenants: []Tenant{{Name: "bob", Provisioner: true, MarketReader: true, MarketWriter: true}}}).LiveObjects(nil)
	if err == nil {
		t.Fatal("cold bootstrap accepted a delegated writer without a UID")
	}
}

func TestFreshTAPRServesOnlyTheInstaller(t *testing.T) {
	objects := TAPRObjects(true)
	if len(objects) != 4 {
		t.Fatalf("unexpected TAPR object count: %d", len(objects))
	}
	want := routeObjects("tapr-http", "tapr-request-info", []any{httpMatch("POST", "/middleware/v1/request/info", "Exact", "")}, []any{serviceAccount(Namespace, "app-service-runtime")})
	want = append(want, server("tapr-http", 9080, map[string]any{"app": "tapr-middleware", "traffic.olares.io/tapr-http-mesh": "required"}))
	for i := range want {
		want[i].SetNamespace("os-platform")
		if !reflect.DeepEqual(objects[i].Object, want[i].Object) {
			t.Fatalf("unexpected TAPR %s/%s", objects[i].GetKind(), objects[i].GetName())
		}
	}
}
