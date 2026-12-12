package launcher

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestLauncherRouteRequiresLinkerdAndCorrectParent(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{}}
	obj.SetNamespace("user-space-alice")
	obj.SetGeneration(2)
	for _, tc := range []struct {
		name, controller, parent, ns, accepted string
		generation                             int64
		want                                   bool
	}{
		{"accepted", "linkerd.io/policy-controller", "bfl-api", "user-space-alice", "True", 2, true},
		{"another controller", "another/controller", "bfl-api", "user-space-alice", "True", 2, false},
		{"wrong server", "linkerd.io/policy-controller", "systemserver-api", "user-space-alice", "True", 2, false},
		{"another tenant", "linkerd.io/policy-controller", "bfl-api", "user-space-bob", "True", 2, false},
		{"rejected", "linkerd.io/policy-controller", "bfl-api", "user-space-alice", "False", 2, false},
		{"stale generation", "linkerd.io/policy-controller", "bfl-api", "user-space-alice", "True", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj.Object["status"] = map[string]any{"parents": []any{map[string]any{
				"controllerName": tc.controller,
				"parentRef":      map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": tc.parent, "namespace": tc.ns},
				"conditions":     []any{map[string]any{"type": "Accepted", "status": tc.accepted, "observedGeneration": tc.generation}},
			}}}
			if got := RouteAccepted(obj, "bfl-api"); got != tc.want {
				t.Fatalf("accepted=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestLauncherWaitsForEachTenantRoute(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
		"status": map[string]any{"parents": []any{map[string]any{
			"controllerName": "linkerd.io/policy-controller",
			"parentRef":      map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "bfl-api"},
			"conditions":     []any{map[string]any{"type": "Accepted", "status": "True"}},
		}}},
	}}
	obj.SetName("bfl-api-frontend-apps")
	obj.SetNamespace("user-space-alice")
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), obj)
	alice := Route{"user-space-alice", "bfl-api-frontend-apps", "bfl-api", ""}
	if err := WaitForRoutes(t.Context(), client, []Route{alice}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	bob := Route{"user-space-bob", alice.Name, alice.Server, ""}
	if err := WaitForRoutes(ctx, client, []Route{alice, bob}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("another tenant's accepted route passed readiness: %v", err)
	}
}

func TestLauncherWaitsForResetAuthorizationAndAuthentication(t *testing.T) {
	const ns = "user-system-alice"
	const policyAPI = "policy.linkerd.io/v1alpha1"
	const routeAPI = "gateway.networking.k8s.io/v1"
	const name = "activation-password"
	route := Route{ns, name, "systemserver-existing-28080", name}
	metadata := map[string]any{"namespace": ns, "name": name}
	httpRoute := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": routeAPI, "kind": "HTTPRoute", "metadata": metadata,
		"status": map[string]any{"parents": []any{map[string]any{
			"controllerName": "linkerd.io/policy-controller",
			"parentRef":      map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": route.Server},
			"conditions":     []any{map[string]any{"type": "Accepted", "status": "True"}},
		}}},
	}}
	policy := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": policyAPI, "kind": "AuthorizationPolicy", "metadata": metadata,
		"spec": map[string]any{
			"targetRef":                  map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name},
			"requiredAuthenticationRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": name}},
		},
	}}
	auth := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": policyAPI, "kind": "MeshTLSAuthentication", "metadata": metadata,
		"spec": map[string]any{"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "name": "bytetrade-controller", "namespace": "user-space-alice"}}},
	}}
	empty := auth.DeepCopy()
	delete(empty.Object, "spec")
	foreign := auth.DeepCopy()
	foreign.SetNamespace("user-system-bob")
	wrong := policy.DeepCopy()
	wrong.Object["spec"].(map[string]any)["targetRef"].(map[string]any)["name"] = "activation-provider"
	for _, tc := range []struct {
		name      string
		resources []runtime.Object
		ready     bool
	}{
		{"accepted route only", nil, false},
		{"missing mTLS binding", []runtime.Object{policy}, false},
		{"empty mTLS binding", []runtime.Object{policy, empty}, false},
		{"wrong namespace", []runtime.Object{policy, foreign}, false},
		{"wrong target", []runtime.Object{wrong, auth}, false},
		{"complete binding", []runtime.Object{policy, auth}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resources := append([]runtime.Object{httpRoute}, tc.resources...)
			client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), resources...)
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			err := WaitForRoutes(ctx, client, []Route{route})
			if tc.ready && err != nil || !tc.ready && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("readiness=%v, want ready=%v", err, tc.ready)
			}
		})
	}
}

func TestProviderReadinessRequiresAnUnboundRootRoute(t *testing.T) {
	const namespace, name, serverName = "user-system-alice", "activation-provider", "systemserver-existing-28080"
	route := Route{namespace, name, serverName, name}
	guard := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"rules": []any{map[string]any{"matches": []any{
			map[string]any{"path": map[string]any{"type": "Exact", "value": "/"}},
		}}},
	}}}
	server := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "policy.linkerd.io/v1beta3", "kind": "Server",
		"metadata": map[string]any{"namespace": namespace, "name": serverName},
		"spec": map[string]any{
			"accessPolicy": "deny", "proxyProtocol": "HTTP/1", "port": int64(28080),
			"podSelector": map[string]any{"matchLabels": map[string]any{"app": "systemserver"}},
		},
	}}
	oldGrant := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "policy.linkerd.io/v1alpha1", "kind": "AuthorizationPolicy",
		"metadata": map[string]any{"namespace": namespace, "name": name},
	}}
	check := func(guard *unstructured.Unstructured, want bool, resources ...runtime.Object) {
		t.Helper()
		client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), resources...)
		ready, err := strictProviderGuardReady(t.Context(), client, guard, route)
		if err != nil || ready != want {
			t.Fatalf("guard ready=%v err=%v, want %v", ready, err, want)
		}
	}
	check(guard, true, server)
	check(guard, false, server, oldGrant)
	check(guard, false)
	broad := server.DeepCopy()
	broad.Object["spec"].(map[string]any)["accessPolicy"] = "cluster-authenticated"
	check(guard, false, broad)
	wrongTarget := server.DeepCopy()
	if err := unstructured.SetNestedField(wrongTarget.Object, "other", "spec", "podSelector", "matchLabels", "app"); err != nil {
		t.Fatal(err)
	}
	check(guard, false, wrongTarget)
	legacy := guard.DeepCopy()
	legacy.Object["spec"].(map[string]any)["rules"].([]any)[0].(map[string]any)["matches"].([]any)[0].(map[string]any)["path"].(map[string]any)["type"] = "PathPrefix"
	check(legacy, false, server)
}

func TestFreshInstallRequiresTenantAuthAndVaultWithoutEntryGateway(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const space = "user-space-alice"
	framework := frameworkmesh.Framework{DirectAuth: true, Phase: frameworkmesh.Prepared, Tenants: []frameworkmesh.Tenant{{Name: "alice"}}}
	objects, err := framework.Objects()
	must(err)
	grants, err := frameworkmesh.DirectTenantGrants("alice")
	must(err)
	objects = append(objects, grants...)
	catalog, err := systemrules.Decode(systemrules.Release())
	must(err)
	for _, r := range catalog.Routes {
		if r.Receiver != "vault" {
			continue
		}
		var accounts []map[string]string
		for _, id := range r.Sources {
			accounts = append(accounts, map[string]string{"namespace": space, "name": catalog.Sources[id].Account})
		}
		objects = append(objects, frameworkmesh.ActivationObjects(r.Parent, r.MeshName, r.Grant+"-alice", r.Matches(), accounts, true)...)
	}
	var live []runtime.Object
	for i := range objects {
		o := &objects[i]
		if o.GetKind() == "HTTPRoute" {
			parents, _, err := unstructured.NestedSlice(o.Object, "spec", "parentRefs")
			must(err)
			o.Object["status"] = map[string]any{"parents": []any{map[string]any{"controllerName": "linkerd.io/policy-controller", "parentRef": parents[0], "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": o.GetGeneration()}}}}}
		}
		live = append(live, o)
	}
	c := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), live...)
	ready, err := Ready(t.Context(), c, "direct-auth", space)
	must(err)
	if !ready {
		t.Fatal("installer waited for an unrelated Gateway grant")
	}
	gvr, err := frameworkmesh.Resource("AuthorizationPolicy")
	must(err)
	api := c.Resource(gvr).Namespace(frameworkmesh.Namespace)
	for _, name := range []string{"auth-reset-alice", "vault-rpc-alice", "vault-preflight-alice"} {
		grant, err := api.Get(t.Context(), name, metav1.GetOptions{})
		must(err)
		must(api.Delete(t.Context(), name, metav1.DeleteOptions{}))
		if ready, _ := Ready(t.Context(), c, "direct-auth", space); ready {
			t.Fatalf("installer continued without %s", name)
		}
		_, err = api.Create(t.Context(), grant, metav1.CreateOptions{})
		must(err)
	}
}
