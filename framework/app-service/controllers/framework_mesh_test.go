package controllers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestAuthEnrollmentHandoffAndRecovery(t *testing.T) {
	ctx := context.Background()
	scope := frameworkmesh.LegacyAuth{Enforce: true, ActivationTenants: []string{"alice"}}
	wanted, err := scope.Objects()
	if err != nil {
		t.Fatal(err)
	}
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: frameworkmesh.AuthEnrollmentName, Namespace: frameworkmesh.Namespace, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Immutable: ptr.To(true), Data: map[string]string{"enrollment": `{"enforce":true,"activationTenants":["alice"]}`}}
	reader := fake.NewClientBuilder().WithObjects(cm).Build()
	r := NetworkPolicyReconciler{DynamicClient: dc}
	want := &wanted[len(wanted)-1]
	gvr, _ := frameworkmesh.Resource(want.GetKind())
	api := dc.Resource(gvr).Namespace(frameworkmesh.Namespace)
	old := want.DeepCopy()
	old.SetUID("original")
	old.SetLabels(map[string]string{catalog.OwnerLabel: "Helm"})
	old.SetAnnotations(map[string]string{"meta.helm.sh/release-name": frameworkmesh.Namespace, "meta.helm.sh/release-namespace": frameworkmesh.Namespace})
	old.Object["spec"].(map[string]any)["accessPolicy"] = "audit"
	if _, err := api.Create(ctx, old, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := reconcilePolicyObject(ctx, dc, "auth-backend", want, nil, false, nil); err == nil {
		t.Fatal("adopted a different live contract")
	}
	old.Object["spec"] = want.Object["spec"]
	if _, err := api.Update(ctx, old, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileAuthEnrollment(ctx, reader); err != nil {
		t.Fatal(err)
	}
	current, err := api.Get(ctx, want.GetName(), meta.GetOptions{})
	if err != nil || current.GetUID() != "original" || current.GetLabels()[catalog.OwnerLabel] != catalog.Owner || current.GetAnnotations()["helm.sh/resource-policy"] != "keep" {
		t.Fatal(current, err)
	}
	before := len(dc.Actions())
	if err := r.reconcileAuthEnrollment(ctx, reader); err != nil {
		t.Fatal(err)
	}
	for _, a := range dc.Actions()[before:] {
		if a.GetVerb() != "get" {
			t.Fatal("unexpected write on retry", a.GetVerb())
		}
	}
	if err := api.Delete(ctx, want.GetName(), meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileAuthEnrollment(ctx, reader); err != nil {
		t.Fatal(err)
	}
	current, err = api.Get(ctx, want.GetName(), meta.GetOptions{})
	if err != nil || !frameworkPolicySpecMatches(want, current) {
		t.Fatal(current, err)
	}
	dc.ClearActions()
	if err := r.reconcileAuthEnrollment(ctx, fake.NewClientBuilder().Build()); err != nil || len(dc.Actions()) != 0 {
		t.Fatal("fresh installation changed Auth posture", err)
	}
	cm.Immutable = ptr.To(false)
	if err := r.reconcileAuthEnrollment(ctx, fake.NewClientBuilder().WithObjects(cm).Build()); err == nil {
		t.Fatal("trusted mutable enrollment")
	}
}

func TestPlatformEnrollmentRevokesOnlyItsOwnGrants(t *testing.T) {
	ctx := t.Context()
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{
		Name: frameworkmesh.PlatformRecord, Namespace: "os-platform", Labels: map[string]string{catalog.OwnerLabel: catalog.Owner},
	}, Data: map[string]string{"phase": "enabled"}}
	newReader := func() client.Reader { return fake.NewClientBuilder().WithObjects(cm).Build() }
	kinds := map[schema.GroupVersionResource]string{}
	for _, k := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		gvr, err := frameworkmesh.Resource(k)
		if err != nil {
			t.Fatal(err)
		}
		kinds[gvr] = k + "List"
	}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds)
	r := NetworkPolicyReconciler{DynamicClient: dc}
	reconcile := func() error { return r.reconcileReleaseMesh(ctx, newReader(), cm.Namespace) }
	if err := reconcile(); err != nil {
		t.Fatal(err)
	}
	gvr, _ := frameworkmesh.Resource("AuthorizationPolicy")
	api := dc.Resource(gvr).Namespace(cm.Namespace)
	current, err := api.Get(ctx, "tapr-request-info", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"retired", "independent"} {
		obj := current.DeepCopy()
		obj.SetName(name)
		obj.SetResourceVersion("")
		if name == "independent" {
			obj.SetLabels(map[string]string{catalog.OwnerLabel: "application"})
		}
		if _, err := api.Create(ctx, obj, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	cm.Data["phase"] = "invalid"
	if err := reconcile(); err == nil {
		t.Fatal("malformed enrollment accepted")
	}
	if _, err := api.Get(ctx, "retired", meta.GetOptions{}); err != nil {
		t.Fatal("pruned with invalid inventory", err)
	}
	cm.Data["phase"] = "enabled"
	if err := reconcile(); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Get(ctx, "retired", meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("did not revoke stale managed policy", err)
	}
	if _, err := api.Get(ctx, "independent", meta.GetOptions{}); err != nil {
		t.Fatal("foreign policy changed", err)
	}
	dc.ClearActions()
	if err := reconcile(); err != nil {
		t.Fatal(err)
	}
	for _, action := range dc.Actions() {
		if action.GetVerb() != "list" {
			t.Fatal("unexpected write on retry", action)
		}
	}
}

func TestFrameworkEnrollmentPinsTheInstallerOwnerOnce(t *testing.T) {
	state := frameworkmesh.Framework{Phase: frameworkmesh.Prepared, Tenants: []frameworkmesh.Tenant{{Name: "alice", Provisioner: true}}}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: frameworkmesh.FrameworkRecord, Namespace: frameworkmesh.Namespace}, Data: map[string]string{"phase": state.Phase, "inventory": string(data)}}
	user := &iam.User{ObjectMeta: meta.ObjectMeta{Name: "alice", UID: "owner-id", Annotations: map[string]string{"bytetrade.io/owner-role": "owner"}}}
	scheme := runtime.NewScheme()
	if err := iam.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user).Build()
	kube := kubefake.NewSimpleClientset(cm)
	r := &NetworkPolicyReconciler{KubeClient: kube}
	if _, err := r.frameworkTenantPolicies(t.Context(), reader, cm, state); err != nil {
		t.Fatal(err)
	}
	pinned, err := kube.CoreV1().ConfigMaps(cm.Namespace).Get(t.Context(), cm.Name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(pinned.Data["inventory"]), &state); err != nil || state.Tenants[0].UserUID != "owner-id" {
		t.Fatal(state, err)
	}
	recreated := user.DeepCopy()
	recreated.UID = "replacement"
	reader = fake.NewClientBuilder().WithScheme(scheme).WithObjects(recreated).Build()
	kube.ClearActions()
	objects, err := r.frameworkTenantPolicies(t.Context(), reader, pinned, state)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if strings.HasSuffix(o.GetName(), "-alice") {
			t.Fatal("re-created owner inherited a former tenant grant", o.GetName())
		}
	}
	if len(kube.Actions()) != 0 {
		t.Fatal("pinned inventory was rewritten")
	}
}

func TestMarketHandoffRequiresTheEnrolledUserUIDAndOriginalContract(t *testing.T) {
	state := frameworkmesh.Framework{Phase: frameworkmesh.StrictMarket, Tenants: []frameworkmesh.Tenant{{Name: "alice", UserUID: "current", MarketReader: true}}}
	objects, err := state.MarketObjects()
	if err != nil {
		t.Fatal(err)
	}
	var want *unstructured.Unstructured
	for i := range objects {
		if objects[i].GetKind() == "HTTPRoute" && objects[i].GetName() == "market-provider-alice" {
			want = &objects[i]
		}
	}
	if want == nil {
		t.Fatal("missing desired route")
	}
	var live *unstructured.Unstructured
	for _, o := range marketTenantGrants("alice", false) {
		if o.GetKind() == want.GetKind() && o.GetName() == want.GetName() {
			live = o
		}
	}
	if live == nil {
		t.Fatal("missing runtime route")
	}
	live.SetUID("original-route")
	live.SetOwnerReferences([]meta.OwnerReference{{APIVersion: iam.SchemeGroupVersion.String(), Kind: "User", Name: "alice", UID: "current", Controller: ptr.To(true)}})
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), live)
	reconcile := func(uid string) error {
		return reconcilePolicyObject(t.Context(), dc, frameworkmesh.FrameworkRecord, want, nil, false, map[string]string{"alice": uid})
	}
	if err := reconcile("recreated"); err == nil {
		t.Fatal("adopted a different tenant instance")
	}
	if err := reconcile("current"); err != nil {
		t.Fatal(err)
	}
	gvr, _ := frameworkmesh.Resource("HTTPRoute")
	result, err := dc.Resource(gvr).Namespace(frameworkmesh.Namespace).Get(t.Context(), want.GetName(), meta.GetOptions{})
	if err != nil || len(result.GetOwnerReferences()) != 0 || result.GetLabels()[catalog.OwnerLabel] != catalog.Owner || result.GetUID() != live.GetUID() {
		t.Fatal(result, err)
	}
}
