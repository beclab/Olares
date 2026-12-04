package trafficpolicy

import (
	"reflect"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	kubescheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	clientfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func tenantMeshFixture(t *testing.T, profile, target string) (*releaseMeshReconciler, *rbac.RoleBinding, client.Client) {
	t.Helper()
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-alice", UID: "first"}}
	b := &rbac.RoleBinding{ObjectMeta: meta.ObjectMeta{
		Namespace: target, Name: "olares-mesh-" + profile + "-alice", UID: "enrollment",
		Labels:          map[string]string{catalog.OwnerLabel: "Helm", releaseMeshLabel: profile},
		Annotations:     map[string]string{"meta.helm.sh/release-name": profile + "-alice", "meta.helm.sh/release-namespace": ns.Name},
		OwnerReferences: []meta.OwnerReference{{APIVersion: "v1", Kind: "Namespace", Name: ns.Name, UID: ns.UID}},
	}, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: meshWriter},
		Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: catalog.Owner, Namespace: "kube-system"}}}
	lists := map[schema.GroupVersionResource]string{}
	for _, k := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		gvr, _ := frameworkmesh.Resource(k)
		lists[gvr] = k + "List"
	}
	dc := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), lists)
	reader := clientfake.NewClientBuilder().WithScheme(kubescheme.Scheme).WithObjects(ns, b).Build()
	return &releaseMeshReconciler{reader: reader, api: dc}, b, reader
}

func TestReleaseMeshTenantGrantLifecycle(t *testing.T) {
	ctx := t.Context()
	r, b, reader := tenantMeshFixture(t, "infisical", "os-protected")
	dc := r.api.(*fake.FakeDynamicClient)
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(b)}
	run := func() error { _, err := r.Reconcile(ctx, req); return err }
	gvr, _ := frameworkmesh.Resource("AuthorizationPolicy")
	api := dc.Resource(gvr).Namespace(b.Namespace)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	o, err := api.Get(ctx, "infisical-alice", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := o.DeepCopy()
	dc.ClearActions()
	if err := run(); err != nil {
		t.Fatal(err)
	}
	for _, a := range dc.Actions() {
		if a.GetVerb() != "list" {
			t.Fatalf("converged binding issued %s", a.GetVerb())
		}
	}
	o.Object["spec"] = map[string]any{}
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	got, err := api.Get(ctx, o.GetName(), meta.GetOptions{})
	if err != nil || !reflect.DeepEqual(got.Object["spec"], want.Object["spec"]) {
		t.Fatalf("drift survived reconciliation: %v", err)
	}
	b.OwnerReferences[0].UID = "stale"
	if err := reader.Update(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil {
		t.Fatal("stale tenant accepted")
	}
	if _, err := api.Get(ctx, o.GetName(), meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("stale grant survived tenant replacement: %v", err)
	}
	b.OwnerReferences[0].UID = "first"
	if err := reader.Update(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	got, err = api.Get(ctx, o.GetName(), meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got.SetOwnerReferences(nil)
	if _, err := api.Update(ctx, got, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil {
		t.Fatal("foreign owner accepted")
	}
	b.Subjects[0].Namespace = "user-space-alice"
	if err := reader.Update(ctx, b); err != nil {
		t.Fatal(err)
	}
	dc.ClearActions()
	if err := run(); err == nil || len(dc.Actions()) != 0 {
		t.Fatal("wrong controller principal was accepted")
	}
}

func TestProviderEnrollmentFollowsReceiverLifecycle(t *testing.T) {
	ctx := t.Context()
	r, binding, workloads := tenantMeshFixture(t, "systemserver", "user-system-alice")
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(binding)}
	gvr, _ := frameworkmesh.Resource("AuthorizationPolicy")
	grants := r.api.Resource(gvr).Namespace(binding.Namespace)
	check := func(wantGrant bool) {
		t.Helper()
		if _, err := r.Reconcile(ctx, req); err != nil {
			t.Fatal(err)
		}
		_, err := grants.Get(ctx, "activation-provider", meta.GetOptions{})
		if (wantGrant && err != nil) || (!wantGrant && !apierrors.IsNotFound(err)) {
			t.Fatalf("compatibility grant wanted=%t, read error=%v", wantGrant, err)
		}
	}
	check(false)
	receiver := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Namespace: binding.Namespace, Name: "system-server"}}
	receiver.Spec.Template.Spec.Containers = []core.Container{{Name: "system-server", Command: []string{"/system-server"}}}
	if err := workloads.Create(ctx, receiver); err != nil {
		t.Fatal(err)
	}
	check(true)
	receiver.Spec.Template.Spec.Containers[0].Args = []string{"--provider-http-mesh-tenant", "alice"}
	if err := workloads.Update(ctx, receiver); err != nil {
		t.Fatal(err)
	}
	check(false)
	receiver.Spec.Template.Spec.Containers[0].Args = nil
	if err := workloads.Update(ctx, receiver); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := workloads.Delete(ctx, receiver); err != nil {
		t.Fatal(err)
	}
	check(false)
}
