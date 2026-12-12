package frameworkmesh

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestDirectTenantAuthReadiness(t *testing.T) {
	objects := map[string]*unstructured.Unstructured{}
	add := func(o unstructured.Unstructured) {
		o.SetGeneration(2)
		if o.GetKind() == "HTTPRoute" {
			o.Object["status"] = map[string]any{"parents": []any{map[string]any{"controllerName": "linkerd.io/policy-controller", "parentRef": map[string]any{"group": policyGroup, "kind": "Server", "name": AuthServer}, "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}}}}}
		}
		objects[o.GetKind()+"/"+o.GetName()] = o.DeepCopy()
	}
	read := func(kind, name string) (*unstructured.Unstructured, error) {
		o := objects[kind+"/"+name]
		if o == nil {
			return nil, fmt.Errorf("missing %s/%s", kind, name)
		}
		return o, nil
	}
	for _, o := range tenantAuthListeners() {
		add(o)
	}
	for _, tenant := range []string{"alice", "bob"} {
		if err := CheckTenantAuth(tenant, read); err == nil {
			t.Fatalf("missing grants accepted for %s", tenant)
		}
		grants, err := DirectTenantGrants(tenant)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range grants {
			add(o)
		}
		if err := CheckTenantAuth(tenant, read); err != nil {
			t.Fatal(err)
		}
	}
	peer, _ := read("MeshTLSAuthentication", "auth-reset-alice")
	before := peer.DeepCopy()
	peer.Object["spec"] = map[string]any{"identityRefs": []any{serviceAccount("user-space-bob", "system-frontend")}}
	if CheckTenantAuth("alice", read) == nil {
		t.Fatal("wrong tenant identity accepted")
	}
	objects["MeshTLSAuthentication/auth-reset-alice"] = before
	route, _ := read("HTTPRoute", "auth-reset-alice")
	route.SetGeneration(3)
	if CheckTenantAuth("alice", read) == nil {
		t.Fatal("stale acceptance accepted")
	}
	if err := CheckTenantAuth("bob", read); err != nil {
		t.Fatal(err)
	}
	route.SetGeneration(2)
	if err := CheckTenantAuth("alice", read); err != nil {
		t.Fatal(err)
	}
}

func TestGatewaySharesOnlyTheVaultGetRoute(t *testing.T) {
	objects := map[string]*unstructured.Unstructured{}
	for _, o := range tenantAuthListeners() {
		id := o.GetKind() + "/" + o.GetName()
		if objects[id] != nil {
			t.Fatalf("duplicate object %s", id)
		}
		if o.GetKind() == "HTTPRoute" {
			o.Object["status"] = map[string]any{"parents": []any{map[string]any{
				"controllerName": "linkerd.io/policy-controller", "parentRef": map[string]any{"group": policyGroup, "kind": "Server", "name": AuthServer},
				"conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(0)}}}}}
		}
		objects[id] = o.DeepCopy()
	}
	read := func(kind, name string) (*unstructured.Unstructured, error) {
		o := objects[kind+"/"+name]
		if o == nil {
			return nil, fmt.Errorf("missing %s/%s", kind, name)
		}
		return o, nil
	}
	if err := CheckGatewayVerify(read); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, sa, ns, route string }{
		{"entry-session-get", "app-gateway-proxy", "os-gateway", "auth-vault-verify"},
		{"auth-vault-verify", "bfl-vault", "os-framework", "auth-vault-verify"},
		{"auth-vault-totp-bind", "bfl-vault", "os-framework", "auth-vault-totp-bind"},
	} {
		auth := objects["AuthorizationPolicy/"+tc.id]
		target, _, _ := unstructured.NestedString(auth.Object, "spec", "targetRef", "name")
		refs, _, _ := unstructured.NestedSlice(objects["MeshTLSAuthentication/"+tc.id].Object, "spec", "identityRefs")
		if target != tc.route || !reflect.DeepEqual(refs, []any{serviceAccount(tc.ns, tc.sa)}) {
			t.Fatalf("unexpected %s target or identities", tc.id)
		}
	}
	delete(objects, "AuthorizationPolicy/entry-session-get")
	if CheckGatewayVerify(read) == nil {
		t.Fatal("granted after gateway GET was revoked")
	}
	if !slices.ContainsFunc(AcceptedCalls(AuthServer, read), func(c rules.HTTPCall) bool { return c.Name == "auth-vault-verify" }) {
		t.Fatal("revocation removed Vault access")
	}
}
