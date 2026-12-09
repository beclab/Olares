package frameworkmesh

import (
	"fmt"
	"testing"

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
