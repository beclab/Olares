package trafficpolicy

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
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

func TestSystemDefaultProjection(t *testing.T) {
	ctx := t.Context()
	r, enrollment, c := tenantMeshFixture(t, "systemserver", "user-system-alice")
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
	r.api = dc
	var err error
	r.system, err = systemrules.Decode(systemrules.Release)
	if err != nil {
		t.Fatal(err)
	}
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
		if err := c.Create(ctx, o); err != nil {
			t.Fatal(err)
		}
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
		if err != nil {
			t.Fatal(err)
		}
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
	if err != nil {
		t.Fatal(err)
	}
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
	if err := c.Get(ctx, client.ObjectKey{Name: "app-gateway-proxy", Namespace: "os-gateway"}, &gateway); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, &gateway); err != nil {
		t.Fatal(err)
	}
	sync(false)
	check("AuthorizationPolicy", "activation-login", false)
	cond(get("activation-login", "app-gateway-proxy"), "False", "Unresolved")
	gateway.SetResourceVersion("")
	gateway.UID = "replaced"
	if err := c.Create(ctx, &gateway); err != nil {
		t.Fatal(err)
	}
	sync(false)
	check("AuthorizationPolicy", "activation-login", false)
	cond(get("activation-login", "app-gateway-proxy"), "False", "BindingChanged")
	// A different catalog with a copied name/digest cannot supply alternate routes.
	cap.Object["spec"].(map[string]any)["reviewRef"] = "changed"
	if _, err := capAPI.Update(ctx, cap, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	sync(false)
	check("AuthorizationPolicy", "activation-vault", false)
	check("AuthorizationPolicy", "activation-provider", true)
}
