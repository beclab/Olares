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
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/stretchr/testify/require"
)

func TestAuthEnrollmentHandoffAndRecovery(t *testing.T) {
	ctx := context.Background()
	scope := frameworkmesh.LegacyAuth{Enforce: true, ActivationTenants: []string{"alice"}}
	wanted, err := scope.Objects()
	require.NoError(t, err)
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
	require.NoError(t, r.reconcileAuthEnrollment(ctx, reader))
	current, err := api.Get(ctx, want.GetName(), meta.GetOptions{})
	if err != nil || current.GetUID() != "original" || current.GetLabels()[catalog.OwnerLabel] != catalog.Owner || current.GetAnnotations()["helm.sh/resource-policy"] != "keep" {
		t.Fatal(current, err)
	}
	before := len(dc.Actions())
	require.NoError(t, r.reconcileAuthEnrollment(ctx, reader))
	for _, a := range dc.Actions()[before:] {
		if a.GetVerb() != "get" {
			t.Fatal("unexpected write on retry", a.GetVerb())
		}
	}
	require.NoError(t, api.Delete(ctx, want.GetName(), meta.DeleteOptions{}))
	require.NoError(t, r.reconcileAuthEnrollment(ctx, reader))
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
		require.NoError(t, err)
		kinds[gvr] = k + "List"
	}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), kinds)
	r := NetworkPolicyReconciler{DynamicClient: dc}
	reconcile := func() error { return r.reconcileReleaseMesh(ctx, newReader(), cm.Namespace) }
	require.NoError(t, reconcile())
	gvr, _ := frameworkmesh.Resource("AuthorizationPolicy")
	api := dc.Resource(gvr).Namespace(cm.Namespace)
	current, err := api.Get(ctx, "tapr-request-info", meta.GetOptions{})
	require.NoError(t, err)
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
	require.NoError(t, reconcile())
	if _, err := api.Get(ctx, "retired", meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("did not revoke stale managed policy", err)
	}
	if _, err := api.Get(ctx, "independent", meta.GetOptions{}); err != nil {
		t.Fatal("foreign policy changed", err)
	}
	dc.ClearActions()
	require.NoError(t, reconcile())
	for _, action := range dc.Actions() {
		if action.GetVerb() != "list" {
			t.Fatal("unexpected write on retry", action)
		}
	}
}

func TestDesktopUserListUpgradeReconcilesTheExistingRoute(t *testing.T) {
	ctx := t.Context()
	all, err := frameworkmesh.DirectTenantSettings("alice")
	require.NoError(t, err)
	var desired []unstructured.Unstructured
	var old []runtime.Object
	for _, obj := range all {
		if obj.GetName() != "users-alice" {
			continue
		}
		desired = append(desired, obj)
		live := obj.DeepCopy()
		live.SetLabels(map[string]string{catalog.OwnerLabel: catalog.Owner, frameworkmesh.MigratedLabel: frameworkmesh.FrameworkRecord})
		live.SetAnnotations(map[string]string{"helm.sh/resource-policy": "keep"})
		if obj.GetKind() == "HTTPRoute" {
			live.SetUID("existing-desktop-users")
			rule := live.Object["spec"].(map[string]any)["rules"].([]any)[0].(map[string]any)
			delete(rule, "filters")
			match := rule["matches"].([]any)[0].(map[string]any)
			match["headers"] = []any{map[string]any{"name": "X-Bfl-User", "type": "Exact", "value": "alice"}}
		}
		old = append(old, live)
	}
	require.Len(t, desired, 3)
	listKinds := map[schema.GroupVersionResource]string{}
	for _, kind := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		gvr, err := frameworkmesh.Resource(kind)
		require.NoError(t, err)
		listKinds[gvr] = kind + "List"
	}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, old...)
	reconcile := func() error {
		return reconcileReleaseObjects(ctx, dc, frameworkmesh.Namespace, frameworkmesh.FrameworkRecord, desired, nil)
	}
	require.NoError(t, reconcile())
	routeGVR, err := frameworkmesh.Resource("HTTPRoute")
	require.NoError(t, err)
	live, err := dc.Resource(routeGVR).Namespace(frameworkmesh.Namespace).Get(ctx, "users-alice", meta.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, types.UID("existing-desktop-users"), live.GetUID())
	require.True(t, frameworkPolicySpecMatches(&desired[0], live))
	dc.ClearActions()
	require.NoError(t, reconcile())
	for _, action := range dc.Actions() {
		require.Equal(t, "list", action.GetVerb())
	}
}

func TestFrameworkEnrollmentPinsTheInstallerOwnerOnce(t *testing.T) {
	state := frameworkmesh.Framework{Phase: frameworkmesh.Prepared, Tenants: []frameworkmesh.Tenant{{Name: "alice", Provisioner: true}}}
	data, err := json.Marshal(state)
	require.NoError(t, err)
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: frameworkmesh.FrameworkRecord, Namespace: frameworkmesh.Namespace}, Data: map[string]string{"phase": state.Phase, "inventory": string(data)}}
	user := &iam.User{ObjectMeta: meta.ObjectMeta{Name: "alice", UID: "owner-id", Annotations: map[string]string{"bytetrade.io/owner-role": "owner"}}}
	scheme := runtime.NewScheme()
	require.NoError(t, iam.AddToScheme(scheme))
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(user).Build()
	kube := kubefake.NewSimpleClientset(cm)
	r := &NetworkPolicyReconciler{KubeClient: kube}
	if _, err := r.frameworkTenantPolicies(t.Context(), reader, cm, state); err != nil {
		t.Fatal(err)
	}
	pinned, err := kube.CoreV1().ConfigMaps(cm.Namespace).Get(t.Context(), cm.Name, meta.GetOptions{})
	require.NoError(t, err)
	if err := json.Unmarshal([]byte(pinned.Data["inventory"]), &state); err != nil || state.Tenants[0].UserUID != "owner-id" {
		t.Fatal(state, err)
	}
	recreated := user.DeepCopy()
	recreated.UID = "replacement"
	reader = fake.NewClientBuilder().WithScheme(scheme).WithObjects(recreated).Build()
	kube.ClearActions()
	objects, err := r.frameworkTenantPolicies(t.Context(), reader, pinned, state)
	require.NoError(t, err)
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
	require.NoError(t, err)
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
	require.NoError(t, reconcile("current"))
	gvr, _ := frameworkmesh.Resource("HTTPRoute")
	result, err := dc.Resource(gvr).Namespace(frameworkmesh.Namespace).Get(t.Context(), want.GetName(), meta.GetOptions{})
	if err != nil || len(result.GetOwnerReferences()) != 0 || result.GetLabels()[catalog.OwnerLabel] != catalog.Owner || result.GetUID() != live.GetUID() {
		t.Fatal(result, err)
	}
}

func TestFreshMarketDesktopRequiresEnrolledActiveIAMUser(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, iam.AddToScheme(scheme))
	require.NoError(t, core.AddToScheme(scheme))
	state := frameworkmesh.Framework{DirectAuth: true, Phase: frameworkmesh.StrictMarket, Tenants: []frameworkmesh.Tenant{
		{Name: "alice", UserUID: "uid-alice", MarketReader: true}, {Name: "bob", UserUID: "uid-bob", MarketReader: true, MarketWriter: true},
	}}
	users := []string{"alice", "bob", "charlie"}
	var initial []client.Object
	for _, name := range users {
		u := &iam.User{ObjectMeta: meta.ObjectMeta{Name: name, UID: types.UID("uid-" + name), Annotations: map[string]string{"bytetrade.io/wizard-status": "completed"}}}
		u.Status.State = "Created"
		ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-" + name, UID: types.UID("namespace-" + name), Labels: map[string]string{"bytetrade.io/ns-owner": name, "bytetrade.io/ns-type": "user-space"}}}
		initial = append(initial, u, ns)
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(initial...).Build()
	r := &NetworkPolicyReconciler{}
	check := func(wantAlice, wantAliceInstall bool) {
		t.Helper()
		objects, err := r.frameworkTenantPolicies(t.Context(), reader, &core.ConfigMap{}, state)
		require.NoError(t, err)
		found := map[string]bool{}
		for _, o := range objects {
			name, desktop := strings.CutPrefix(o.GetName(), "market-desktop-")
			if !desktop || o.GetKind() != "HTTPRoute" {
				continue
			}
			rules, _, _ := unstructured.NestedSlice(o.Object, "spec", "rules")
			install := false
			for _, raw := range rules[0].(map[string]any)["matches"].([]any) {
				m := raw.(map[string]any)
				if m["headers"].([]any)[0].(map[string]any)["value"] != name {
					t.Fatal("tenant mismatch", m)
				}
				if strings.HasSuffix(m["path"].(map[string]any)["value"].(string), "/install$") {
					install = true
				}
			}
			found[name] = install
		}
		alice, ok := found["alice"]
		if ok != wantAlice || alice != wantAliceInstall || !found["bob"] {
			t.Fatal("wrong grants", found)
		}
		if _, ok := found["charlie"]; ok {
			t.Fatal("unregistered tenant granted")
		}
	}
	check(true, false)
	alice := initial[0].(*iam.User)
	var authz *unstructured.Unstructured
	for _, o := range marketLifecycleResources("alice") {
		if o.GetName() != "market-lifecycle-alice" {
			continue
		}
		o.SetOwnerReferences([]meta.OwnerReference{*meta.NewControllerRef(alice, iam.SchemeGroupVersion.WithKind("User"))})
		require.NoError(t, reader.Create(t.Context(), o))
		if o.GetKind() == "AuthorizationPolicy" {
			authz = o
		}
	}
	check(true, true)
	require.NoError(t, reader.Delete(t.Context(), authz))
	check(true, false)
	state.Tenants[0].MarketReader = false
	check(false, false)
	state.Tenants[0].MarketReader = true
	state.Tenants[0].UserUID = "old-alice"
	check(false, false)
	state.Tenants[0].UserUID = "uid-alice"
	alice.Annotations["bytetrade.io/wizard-status"] = "pending"
	require.NoError(t, reader.Update(t.Context(), alice))
	check(false, false)
}
