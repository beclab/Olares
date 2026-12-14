package trafficpolicy

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktest "k8s.io/client-go/testing"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func systemPolicyAPI() *dynamicfake.FakeDynamicClient {
	listKinds := map[schema.GroupVersionResource]string{}
	for _, kind := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		gvr, _ := frameworkmesh.Resource(kind)
		listKinds[gvr] = kind + "List"
	}
	for plural, kind := range map[string]string{"appaccesspolicies": "AppAccessPolicy", "appcapabilitysets": "AppCapabilitySet"} {
		listKinds[accessAPI.WithResource(plural)] = kind + "List"
	}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	dc.PrependReactor("create", "*", func(a ktest.Action) (bool, runtime.Object, error) {
		o := a.(ktest.CreateAction).GetObject().(*unstructured.Unstructured)
		o.SetUID(types.UID("uid-" + o.GetName()))
		o.SetGeneration(1)
		return false, nil, nil
	})
	return dc
}

func TestSystemDefaultProjection(t *testing.T) {
	ctx := t.Context()
	r, enrollment, c := tenantMeshFixture(t, "systemserver", "user-system-alice")
	dc := systemPolicyAPI()
	r.api = dc
	var err error
	legacy, err := os.ReadFile("../../networkpolicy/systemrules/testdata/legacy-activation.json")
	require.NoError(t, err)
	r.system, err = systemrules.Decode(string(legacy))
	require.NoError(t, err)
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(enrollment)}
	sync := func(wantErr bool) {
		t.Helper()
		_, err := r.Reconcile(ctx, req)
		if (err != nil) != wantErr {
			t.Fatalf("system reconcile error = %v, want error %v", err, wantErr)
		}
	}
	system, space := enrollment.Namespace, "user-space-alice"
	create := func(o client.Object) {
		t.Helper()
		o.SetUID(types.UID(o.GetName() + "-uid"))
		require.NoError(t, c.Create(ctx, o))
	}
	for _, ns := range []string{system, "os-gateway"} {
		create(&core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}})
	}
	workload := func(ns, name, sa string, labels map[string]string) *apps.Deployment {
		return &apps.Deployment{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: name, Labels: labels}, Spec: apps.DeploymentSpec{Selector: &meta.LabelSelector{MatchLabels: labels}, Template: core.PodTemplateSpec{Spec: core.PodSpec{ServiceAccountName: sa, Containers: []core.Container{{Name: "system-server", Command: []string{"/system-server"}, Ports: []core.ContainerPort{{Name: "auth-proxy", ContainerPort: 9091}, {Name: "bfl-proxy", ContainerPort: 3000}}}}}}}}
	}
	receiver := workload(system, "system-server", "bytetrade-sys-ops", map[string]string{"app": "systemserver"})
	create(receiver)
	auth := func(kind, name string) (*unstructured.Unstructured, error) {
		gvr, _ := frameworkmesh.Resource(kind)
		return dc.Resource(gvr).Namespace(system).Get(ctx, name, meta.GetOptions{})
	}
	check := func(kind, name string, exists bool) *unstructured.Unstructured {
		t.Helper()
		o, err := auth(kind, name)
		if exists && err != nil || !exists && !apierrors.IsNotFound(err) {
			t.Fatalf("%s/%s exists=%t err=%v", kind, name, exists, err)
		}
		return o
	}
	sync(false)
	check("Server", "systemserver-existing-9091", true)
	check("AuthorizationPolicy", "activation-login", false)
	check("AuthorizationPolicy", "activation-provider", true)
	for _, pair := range [][2]string{{system, "bytetrade-sys-ops"}, {space, "bfl-wizard"}, {space, "system-frontend"}, {"os-gateway", "app-gateway-proxy"}} {
		create(&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Namespace: pair[0], Name: pair[1]}})
	}
	for _, src := range r.system.Sources {
		name := src.Deployment
		if name == "" {
			name = "generated-gateway"
		}
		create(workload(src.SourceNamespace(space), name, src.Account, src.Selector))
	}
	for _, route := range r.system.Routes[:2] {
		create(&core.Service{ObjectMeta: meta.ObjectMeta{Namespace: system, Name: route.Service}, Spec: core.ServiceSpec{Selector: map[string]string{"app": "systemserver"}, Ports: []core.ServicePort{{Port: int32(route.Port)}}}})
	}
	sync(false)
	policies := dc.Resource(accessAPI.WithResource("appaccesspolicies")).Namespace(accessNamespace)
	all, err := policies.List(ctx, meta.ListOptions{})
	if err != nil || len(all.Items) != 4 {
		t.Fatalf("system grant inventory: %v, %d", err, len(all.Items))
	}
	get := func(route, sa string) *unstructured.Unstructured {
		t.Helper()
		o, err := policies.Get(ctx, "system-"+system+"-uid."+route+"."+sa, meta.GetOptions{})
		require.NoError(t, err)
		return o
	}
	cond := func(o *unstructured.Unstructured, status, reason string) {
		t.Helper()
		cs, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
		if len(cs) != 1 {
			t.Fatalf("missing projection status for %s", o.GetName())
		}
		v := cs[0].(map[string]any)
		if v["reason"] != reason || v["status"] != status {
			t.Fatalf("condition = %v", v)
		}
	}
	gw := get("activation-login", "app-gateway-proxy")
	cond(gw, "True", "Applied")
	capsName, _, _ := unstructured.NestedString(gw.Object, "spec", "binding", "target", "capabilitySetRef", "name")
	capAPI := dc.Resource(accessAPI.WithResource("appcapabilitysets")).Namespace(accessNamespace)
	cap, err := capAPI.Get(ctx, capsName, meta.GetOptions{})
	require.NoError(t, err)
	caps, _, _ := unstructured.NestedSlice(cap.Object, "spec", "capabilities")
	if !reflect.DeepEqual(caps[0].(map[string]any)["rules"], r.system.Routes[0].Rules()) {
		t.Fatal("queryable capability differs from approved HTTP matches")
	}
	for _, route := range []string{"activation-vault", "activation-vault-preflight"} {
		o := get(route, "bfl-wizard")
		o.Object["spec"].(map[string]any)["desiredState"] = "Revoked"
		if _, err := policies.Update(ctx, o, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	sync(false)
	sync(false)
	cond(get("activation-vault", "bfl-wizard"), "False", "Revoked")
	check("AuthorizationPolicy", "activation-vault-preflight", false)
	mtls := check("MeshTLSAuthentication", "activation-vault", true)
	refs, _, _ := unstructured.NestedSlice(mtls.Object, "spec", "identityRefs")
	if fmt.Sprint(refs) != "[map[kind:ServiceAccount name:system-frontend namespace:user-space-alice]]" {
		t.Fatalf("wrong surviving principals: %v", refs)
	}
	var gateway core.ServiceAccount
	require.NoError(t, c.Get(ctx, client.ObjectKey{Name: "app-gateway-proxy", Namespace: "os-gateway"}, &gateway))
	require.NoError(t, c.Delete(ctx, &gateway))
	sync(false)
	check("AuthorizationPolicy", "activation-login", false)
	cond(get("activation-login", "app-gateway-proxy"), "False", "Unresolved")
	gateway.SetResourceVersion("")
	gateway.UID = "replaced"
	require.NoError(t, c.Create(ctx, &gateway))
	sync(false)
	check("AuthorizationPolicy", "activation-login", false)
	cond(get("activation-login", "app-gateway-proxy"), "False", "BindingChanged")
	// A CR edit can change the approved path without losing immutable binding
	// history or granting a new permission to the explicitly revoked wizard.
	previous := r.system
	r.system, err = systemrules.Decode(strings.ReplaceAll(string(legacy), `"/server/"`, `"/fresh/"`))
	require.NoError(t, err)
	sync(false)
	revision, err := policies.Get(ctx, "system-"+system+"-uid.activation-vault.system-frontend."+r.system.Digest[7:31], meta.GetOptions{})
	require.NoError(t, err)
	cond(revision, "True", "Applied")
	_, err = policies.Get(ctx, "system-"+system+"-uid.activation-vault.bfl-wizard."+r.system.Digest[7:31], meta.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))
	changed := check("HTTPRoute", "activation-vault", true)
	require.Contains(t, fmt.Sprint(changed.Object["spec"]), "/fresh/")
	r.system = previous
	sync(false)
	// A different catalog with a copied name/digest cannot supply alternate routes.
	cap.Object["spec"].(map[string]any)["reviewRef"] = "changed"
	if _, err := capAPI.Update(ctx, cap, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	sync(false)
	check("AuthorizationPolicy", "activation-vault", false)
	check("AuthorizationPolicy", "activation-provider", true)
}

// Exercise the installed release catalog against two live tenant identities and a
// single shared receiver. A RoleBinding controls only grants bearing its own UID.
func TestDirectActivationEnrollmentAndRevocation(t *testing.T) {
	ctx := t.Context()
	const framework = "os-framework"
	r, alice, workloads := tenantMeshFixture(t, "launcher", framework)
	r.direct = true
	var err error
	r.system, err = systemrules.Decode(systemrules.Release())
	require.NoError(t, err)
	r.api = systemPolicyAPI()
	create := func(o client.Object) {
		t.Helper()
		o.SetUID(types.UID("uid-" + o.GetNamespace() + "-" + o.GetName()))
		require.NoError(t, workloads.Create(ctx, o))
	}
	for _, ns := range []string{framework, "os-gateway", "user-space-bob"} {
		create(&core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}})
	}
	bob := alice.DeepCopy()
	bob.Name = "olares-mesh-launcher-bob"
	bob.ResourceVersion = ""
	bob.OwnerReferences[0].Name = "user-space-bob"
	bob.OwnerReferences[0].UID = "uid--user-space-bob"
	bob.Annotations["meta.helm.sh/release-namespace"] = "user-space-bob"
	bob.Annotations["meta.helm.sh/release-name"] = "launcher-bob"
	create(bob)
	global := alice.DeepCopy()
	global.Name = "olares-mesh-os-framework"
	global.ResourceVersion = ""
	global.OwnerReferences = nil
	global.Labels[releaseMeshLabel] = framework
	global.Annotations["meta.helm.sh/release-name"] = framework
	global.Annotations["meta.helm.sh/release-namespace"] = framework
	create(global)
	sync := func(b *rbac.RoleBinding) {
		t.Helper()
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)})
		require.NoError(t, err)
	}
	get := func(kind, name string, exists bool) *unstructured.Unstructured {
		t.Helper()
		gvr, _ := frameworkmesh.Resource(kind)
		o, err := r.api.Resource(gvr).Namespace(framework).Get(ctx, name, meta.GetOptions{})
		if exists && err != nil || !exists && !apierrors.IsNotFound(err) {
			t.Fatalf("%s/%s exists=%t, err=%v", kind, name, exists, err)
		}
		return o
	}
	sync(global)
	sync(alice)
	get("AuthorizationPolicy", "authelia-entry-verify", false)
	get("AuthorizationPolicy", "vault-rpc-alice", false)
	deploy := func(ns, name string, e systemrules.Endpoint, ports []core.ContainerPort) {
		create(&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: e.Account}})
		create(&apps.Deployment{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: name, Labels: e.Selector}, Spec: apps.DeploymentSpec{Selector: &meta.LabelSelector{MatchLabels: e.Selector}, Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: e.Selector}, Spec: core.PodSpec{ServiceAccountName: e.Account, Containers: []core.Container{{Name: "receiver", Ports: ports}}}}}})
	}
	vault := r.system.Receivers["vault"]
	deploy(framework, vault.Deployment, vault, []core.ContainerPort{{Name: "server", ContainerPort: 3000}})
	create(&core.Service{ObjectMeta: meta.ObjectMeta{Namespace: framework, Name: "vault-server"}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: vault.Selector, Ports: []core.ServicePort{{Name: "server", Port: 3000}}}})
	for _, ns := range []string{"user-space-alice", "user-space-bob"} {
		for _, id := range []string{"wizard", "desktop"} {
			e := r.system.Sources[id]
			deploy(ns, e.Deployment, e, nil)
		}
	}
	sync(global)
	sync(alice)
	sync(bob)
	get("AuthorizationPolicy", "authelia-entry-verify", false)
	policies := r.api.Resource(accessAPI.WithResource("appaccesspolicies")).Namespace(accessNamespace)
	all, err := policies.List(ctx, meta.ListOptions{})
	if err != nil || len(all.Items) != 6 {
		t.Fatalf("want only 3 Vault grants per tenant, got %d: %v", len(all.Items), err)
	}
	caps, err := r.api.Resource(accessAPI.WithResource("appcapabilitysets")).Namespace(accessNamespace).Get(ctx, capabilityRecord(r.system).GetName(), meta.GetOptions{})
	require.NoError(t, err)
	require.NoError(t, workloads.Create(ctx, caps))
	for i := range all.Items {
		require.NoError(t, workloads.Create(ctx, &all.Items[i]))
	}
	require.NoError(t, VerifyActivationGrants(ctx, workloads, "user-space-alice"))
	require.NoError(t, VerifyActivationGrants(ctx, workloads, "user-space-bob"))
	probe := systemObject("AppAccessPolicy", "system-first.activation-vault.bfl-wizard", nil)
	require.NoError(t, workloads.Get(ctx, client.ObjectKeyFromObject(probe), probe))
	probe.Object["spec"].(map[string]any)["desiredState"] = "Revoked"
	require.NoError(t, workloads.Update(ctx, probe))
	require.Error(t, VerifyActivationGrants(ctx, workloads, "user-space-alice"))
	require.NoError(t, VerifyActivationGrants(ctx, workloads, "user-space-bob"))
	identities := func(grant, ns string, names ...string) {
		t.Helper()
		o := get("MeshTLSAuthentication", grant, true)
		get("AuthorizationPolicy", grant, true)
		refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "identityRefs")
		var want []any
		for _, name := range names {
			want = append(want, map[string]any{"kind": "ServiceAccount", "namespace": ns, "name": name})
		}
		if !reflect.DeepEqual(refs, want) {
			t.Fatalf("%s identityRefs %v, want %v", grant, refs, want)
		}
	}
	identities("vault-rpc-alice", "user-space-alice", "bfl-wizard", "system-frontend")
	identities("vault-preflight-alice", "user-space-alice", "bfl-wizard")
	revoke := func(name string) {
		t.Helper()
		o, err := policies.Get(ctx, name, meta.GetOptions{})
		require.NoError(t, err)
		o.Object["spec"].(map[string]any)["desiredState"] = "Revoked"
		if _, err := policies.Update(ctx, o, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	revoke("system-first.activation-vault.bfl-wizard")
	revoke("system-first.activation-vault-preflight.bfl-wizard")
	for i := 0; i < 2; i++ {
		sync(global)
		sync(alice)
		sync(bob)
	}
	identities("vault-rpc-alice", "user-space-alice", "system-frontend")
	identities("vault-rpc-bob", "user-space-bob", "bfl-wizard", "system-frontend")
	identities("vault-preflight-bob", "user-space-bob", "bfl-wizard")
	get("AuthorizationPolicy", "vault-preflight-alice", false)
	get("AuthorizationPolicy", "authelia-entry-verify", false)
	get("HTTPRoute", "authelia-entry-verify", false)
	alice.OwnerReferences[0].UID = "replaced"
	require.NoError(t, workloads.Update(ctx, alice))
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(alice)}); err == nil {
		t.Fatal("accepted a replaced tenant namespace")
	}
	get("AuthorizationPolicy", "vault-rpc-alice", false)
	identities("vault-rpc-bob", "user-space-bob", "bfl-wizard", "system-frontend")
	o, err := policies.Get(ctx, "system-first.activation-vault.system-frontend", meta.GetOptions{})
	require.NoError(t, err)
	cond, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
	if len(cond) != 1 || cond[0].(map[string]any)["reason"] != "Unresolved" {
		t.Fatalf("stale tenant projection status: %v", cond)
	}
	r.system = &systemrules.Catalog{}
	sync(bob)
	get("AuthorizationPolicy", "vault-rpc-bob", false)
	get("AuthorizationPolicy", "vault-preflight-bob", false)
}
