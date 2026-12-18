package access

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestBuiltinCatalog(t *testing.T) {
	d, err := builtins()
	require.NoError(t, err)
	require.Len(t, d.sets, 10)
	require.Len(t, d.policies, 26)
	for _, input := range []string{"", "not: [valid", "kind: Unknown", "kind: AppAccessPolicy"} {
		_, err = loadBuiltins(fstest.MapFS{"builtin/invalid.yaml": {Data: []byte(input)}})
		require.Error(t, err)
	}
	for _, bad := range []string{"{", "{}", `{"digest":"d","sets":{"x":""},"policies":{}}`} {
		_, err = readInventory(bad)
		require.Error(t, err)
	}
}

func grantFixture(t *testing.T) (Registry, *dynamicfake.FakeDynamicClient, SystemGrantReconciler) {
	t.Helper()
	ctx := t.Context()
	k := fake.NewClientset(&core.Namespace{ObjectMeta: meta.ObjectMeta{Name: Namespace, UID: "installation", Labels: map[string]string{ManagedKey: "true"}, Annotations: map[string]string{NamespacesKey: `{"os-framework":"framework/true"}`}}},
		&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: Executor, Namespace: Namespace, UID: "executor"}},
		&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: Registrar, Namespace: Namespace, UID: "registrar"}})
	gv := schema.GroupVersion{Group: Group, Version: Version}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gv.WithResource("appcapabilitysets"): setKind + "List", gv.WithResource("appaccesspolicies"): policyKind + "List"})
	dc.PrependReactor("list", "*", func(a kt.Action) (bool, runtime.Object, error) {
		gvr := a.GetResource()
		kind := setKind
		if gvr.Resource == "appaccesspolicies" {
			kind = policyKind
		}
		obj, err := dc.Tracker().List(gvr, gv.WithKind(kind), Namespace)
		require.NoError(t, err)
		obj.(meta.ListInterface).SetResourceVersion("1")
		return true, obj, nil
	})
	dc.PrependReactor("create", "*", func(a kt.Action) (bool, runtime.Object, error) {
		obj := a.(kt.CreateAction).GetObject().(*unstructured.Unstructured)
		obj.SetUID(types.UID("uid-" + obj.GetName()))
		return false, nil, nil
	})
	r := Registry{Client: k, Dynamic: dc}
	a, scope, err := r.Platform(ctx, "installation")
	require.NoError(t, err)
	g, err := a.Registration([]byte("ca"), "installation", scope)
	require.NoError(t, err)
	_, err = k.AdmissionregistrationV1().ValidatingWebhookConfigurations().Create(ctx, g, meta.CreateOptions{})
	require.NoError(t, err)
	return r, dc, SystemGrantReconciler{Registry: r, Installation: "installation", Executor: "executor"}
}

func TestBuiltinReconcileAndRecovery(t *testing.T) {
	ctx := t.Context()
	r, dc, w := grantFixture(t)
	run := func() error {
		res, err := w.Reconcile(ctx, reconcile.Request{})
		if err == nil {
			require.Positive(t, res.RequeueAfter)
		}
		return err
	}
	require.NoError(t, run())
	require.Empty(t, dc.Actions(), "no publication until the admission owner enrolls its catalog")
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "r1"))
	w.Executor = "changed"
	require.Error(t, run())
	w.Executor = "executor"
	delay := true
	dc.PrependReactor("create", "appcapabilitysets", func(a kt.Action) (bool, runtime.Object, error) {
		if delay && a.(kt.CreateAction).GetObject().(*unstructured.Unstructured).GetName() == "auth-api-v1" {
			return true, nil, apierrors.NewServiceUnavailable("pending receiver")
		}
		return false, nil, nil
	})
	require.NoError(t, run())
	c, err := r.systemCatalog(ctx)
	require.NoError(t, err)
	require.Len(t, c.Sets, 9)
	require.NotNil(t, c.Policies["desktop-vault"])
	require.Nil(t, c.Policies["desktop-auth-access"])
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "r1"))
	delay = false
	require.NoError(t, run())
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "r1"))
	a, err := r.Guarded(ctx, "installation")
	require.NoError(t, err)
	require.Equal(t, "r1", a.inventory.Revision)
	require.Len(t, a.inventory.Sets, 10)
	require.Len(t, a.inventory.Policies, 26)
	dc.ClearActions()
	require.NoError(t, run())
	for _, op := range dc.Actions() {
		require.Equal(t, "list", op.GetVerb())
	}
	policies := r.resource("appaccesspolicies")
	opts := meta.GetOptions{}
	p, err := policies.Get(ctx, "desktop-vault", opts)
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"))
	_, err = policies.Update(ctx, p, meta.UpdateOptions{})
	require.NoError(t, err)
	require.NoError(t, policies.Delete(ctx, "wizard-vault", meta.DeleteOptions{}))
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "r2"))
	require.ErrorContains(t, run(), "revoked")
	a, err = r.Guarded(ctx, "installation")
	require.NoError(t, err)
	require.Empty(t, a.inventory.Revision)
	require.NotEmpty(t, a.inventory.Policies["wizard-vault"])
	_, err = policies.Get(ctx, "wizard-vault", opts)
	require.True(t, apierrors.IsNotFound(err))
	p, err = policies.Get(ctx, "desktop-vault", opts)
	require.NoError(t, err)
	require.Equal(t, "Revoked", stringAt(p, "spec", "desiredState"))
	alias, err := policies.Get(ctx, "desktop-operations", opts)
	require.NoError(t, err)
	alias.SetUID("replacement")
	_, err = policies.Update(ctx, alias, meta.UpdateOptions{})
	require.NoError(t, err)
	require.ErrorContains(t, run(), "desktop-operations")
}

func TestBuiltinAdmissionExactCreate(t *testing.T) {
	ctx := t.Context()
	r, _, _ := grantFixture(t)
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "r1"))
	a, err := r.Guarded(ctx, "installation")
	require.NoError(t, err)
	d, err := builtins()
	require.NoError(t, err)
	request := func(o *unstructured.Unstructured) admission.AdmissionRequest {
		resource := "appaccesspolicies"
		if o.GetKind() == setKind {
			resource = "appcapabilitysets"
		}
		req := admission.AdmissionRequest{Namespace: Namespace, Name: o.GetName(), Operation: admission.Create, Resource: meta.GroupVersionResource{Group: Group, Version: Version, Resource: resource}}
		req.UserInfo.Username = "system:serviceaccount:" + Namespace + ":" + Executor
		req.UserInfo.UID = "executor"
		req.Object.Raw, err = json.Marshal(o)
		require.NoError(t, err)
		return req
	}
	for _, group := range []map[string]*unstructured.Unstructured{d.sets, d.policies} {
		for _, o := range group {
			req := request(o)
			require.NoError(t, a.Writers.Check(req))
			req.UserInfo.UID = "wrong"
			require.Error(t, a.Writers.Check(req))
			req = request(o)
			req.Operation = admission.Update
			require.Error(t, a.Writers.Check(req))
			mutated := o.DeepCopy()
			mutated.SetName("foreign")
			require.Error(t, a.Writers.Check(request(mutated)))
			changed := o.DeepCopy()
			changed.Object["spec"].(map[string]any)["extra"] = "unauthorized"
			require.Error(t, a.Writers.Check(request(changed)))
		}
	}
	set := d.sets["app-service-api-v1"]
	p := d.policies["desktop-read-system-envs"]
	ok := func(o *unstructured.Unstructured) bool { return a.Admit(ctx, r, request(o), time.Now()) }
	require.False(t, ok(set), "missing receiver")
	ns := "os-framework"
	metaFor := func(name string) meta.ObjectMeta {
		return meta.ObjectMeta{Name: name, Namespace: ns, UID: types.UID(name)}
	}
	labels := map[string]string{"app": "app-service"}
	_, err = r.Client.CoreV1().ServiceAccounts(ns).Create(ctx, &core.ServiceAccount{ObjectMeta: metaFor("app-service-runtime")}, meta.CreateOptions{})
	require.NoError(t, err)
	_, err = r.Client.AppsV1().StatefulSets(ns).Create(ctx, &apps.StatefulSet{ObjectMeta: metaFor("app-service"), Spec: apps.StatefulSetSpec{Selector: &meta.LabelSelector{MatchLabels: labels}, Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: labels}, Spec: core.PodSpec{ServiceAccountName: "app-service-runtime"}}}}, meta.CreateOptions{})
	require.NoError(t, err)
	_, err = r.Client.CoreV1().Services(ns).Create(ctx, &core.Service{ObjectMeta: metaFor("app-service"), Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: labels, Ports: []core.ServicePort{{Name: "api", Port: 6755, Protocol: core.ProtocolTCP, TargetPort: intstr.FromInt(6755)}}}}, meta.CreateOptions{})
	require.NoError(t, err)
	require.True(t, ok(set))
	require.False(t, ok(p), "target must exist")
	live, err := r.resource("appcapabilitysets").Create(ctx, set.DeepCopy(), meta.CreateOptions{})
	require.NoError(t, err)
	require.True(t, ok(p))
	a.inventory.Sets[set.GetName()] = "replaced"
	require.False(t, ok(p))
	a.inventory.Sets[set.GetName()] = live.GetUID()
	require.False(t, ok(set), "do not recreate an enrolled object")
	raw, err := json.Marshal(live.Object)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(strings.Replace(string(raw), "systemenvs", "forbidden", 1)), &live.Object))
	_, err = r.resource("appcapabilitysets").Update(ctx, live, meta.UpdateOptions{})
	require.NoError(t, err)
	require.False(t, ok(p), "a matching name does not authorize a substituted path")
}

func TestExistingRevocationAndDamagedInventory(t *testing.T) {
	ctx := t.Context()
	r, _, worker := grantFixture(t)
	d, err := builtins()
	require.NoError(t, err)
	policy := d.policies["desktop-vault"].DeepCopy()
	require.NoError(t, unstructured.SetNestedField(policy.Object, "Revoked", "spec", "desiredState"))
	policies := r.resource("appaccesspolicies")
	previous, err := policies.Create(ctx, policy, meta.CreateOptions{})
	require.NoError(t, err)
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "rev"))
	a, err := r.Guarded(ctx, "installation")
	require.NoError(t, err)
	require.Equal(t, previous.GetUID(), a.inventory.pin(policy))
	require.Empty(t, a.inventory.Revision)
	req := policy.DeepCopy()
	req.SetKind("AppAccessRequest")
	require.Empty(t, a.inventory.pin(req))
	require.NoError(t, policies.Delete(ctx, policy.GetName(), meta.DeleteOptions{}))
	_, err = worker.Reconcile(ctx, reconcile.Request{})
	require.ErrorContains(t, err, "desktop-vault")
	_, err = policies.Get(ctx, policy.GetName(), meta.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))
	configs := r.Client.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	g, err := configs.Get(ctx, GuardName, meta.GetOptions{})
	require.NoError(t, err)
	g.Annotations[builtinKey] = "invalid"
	_, err = configs.Update(ctx, g, meta.UpdateOptions{})
	require.NoError(t, err)
	a, err = r.Guarded(ctx, "installation")
	require.ErrorIs(t, err, ErrGuardDrift)
	require.True(t, a.WithdrawOnly())
	require.Error(t, r.RecordBuiltins(ctx, "installation", "rev"))
	_, err = worker.Reconcile(ctx, reconcile.Request{})
	require.Error(t, err)
}

func TestBuiltinReceiptRequiresPublishedUIDs(t *testing.T) {
	ctx := t.Context()
	r, _, worker := grantFixture(t)
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "r1"))
	_, err := worker.Reconcile(ctx, reconcile.Request{})
	require.NoError(t, err)
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "r1"))
	a, err := r.Guarded(ctx, "installation")
	require.NoError(t, err)
	_, err = a.BuiltinPolicies(ctx, r, "r2")
	require.Error(t, err)
	_, err = a.BuiltinPolicies(ctx, r, "r1")
	require.Error(t, err)
	catalog, err := r.systemCatalog(ctx)
	require.NoError(t, err)
	for plural, objs := range map[string]map[string]*unstructured.Unstructured{"appcapabilitysets": catalog.Sets, "appaccesspolicies": catalog.Policies} {
		for _, o := range objs {
			_, err = r.status(ctx, plural, o, "publication", map[string]any{"uid": string(o.GetUID())})
			require.NoError(t, err)
		}
	}
	grants, err := a.BuiltinPolicies(ctx, r, "r1")
	require.NoError(t, err)
	require.Len(t, grants.Sets, 10)
	require.Len(t, grants.Policies, 26)
	a.inventory.Policies["desktop-vault"] = "another-uid"
	_, err = a.BuiltinPolicies(ctx, r, "r1")
	require.ErrorContains(t, err, "desktop-vault")
}

func TestBuiltinDoesNotRecreateReferencedTarget(t *testing.T) {
	ctx := t.Context()
	r, _, w := grantFixture(t)
	d, err := builtins()
	require.NoError(t, err)
	_, err = r.resource("appaccesspolicies").Create(ctx, d.policies["desktop-vault"].DeepCopy(), meta.CreateOptions{})
	require.NoError(t, err)
	require.NoError(t, r.RecordBuiltins(ctx, "installation", "r1"))
	_, err = w.Reconcile(ctx, reconcile.Request{})
	require.ErrorContains(t, err, "missing referenced capability set vault-rpc-v1")
	c, err := r.systemCatalog(ctx)
	require.NoError(t, err)
	require.Nil(t, c.Sets["vault-rpc-v1"])
	require.Nil(t, c.Policies["wizard-vault"])
	require.NotNil(t, c.Policies["desktop-auth-access"])
}
