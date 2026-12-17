package access

import (
	"testing"

	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	reg "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestNativeAuthorityAndPublication(t *testing.T) {
	ctx := t.Context()
	control := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: Namespace, UID: "release", Annotations: map[string]string{NamespacesKey: `{"os-framework":"ns/true","user-space-alice":"ns-alice/false"}`}}}
	t0, live := receiverFixture()
	workload := &apps.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: t0.Service, Namespace: t0.Namespace, UID: t0.WorkloadUID}}
	workload.Spec.Selector = &metav1.LabelSelector{MatchLabels: t0.Selector}
	workload.Spec.Template.Labels = t0.Selector
	workload.Spec.Template.Spec.ServiceAccountName = t0.Account
	i := desktop("alice")
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "olares-app-deployment", Namespace: i.Namespace, UID: i.WorkloadUID}}
	d.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": i.Application}}
	d.Spec.Template.Labels = d.Spec.Selector.MatchLabels
	d.Spec.Template.Spec.ServiceAccountName = i.Account
	k := fake.NewClientset(control, &live.Namespace, &live.Service, &live.Account, workload, d)
	account := func(ns, name string, id types.UID) {
		require.NoError(t, k.Tracker().Add(&core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, UID: id}}))
	}
	account(i.Namespace, i.Account, i.AccountUID)
	account("kube-system", "replicaset-controller", "rc")
	account("kube-system", "statefulset-controller", "sc")
	for _, role := range WriterRoles() {
		account(Namespace, role.Name, types.UID(role.Name))
	}
	k.PrependReactor("list", "replicasets", func(kt.Action) (bool, runtime.Object, error) {
		rs := apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{UID: "rs", OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", UID: i.WorkloadUID, Controller: ptr.To(true)}}}}
		return true, &apps.ReplicaSetList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: []apps.ReplicaSet{rs}}, nil
	})
	src := new(unstructured.Unstructured)
	src.SetGroupVersionKind(Applications.GroupVersion().WithKind("Application"))
	src.SetName(app.AppResourceName(i.Application, i.Namespace))
	src.SetUID(i.InstallationUID)
	src.SetAnnotations(map[string]string{AccountKey: string(i.AccountUID), WorkloadKey: string(i.WorkloadUID)})
	src.Object["spec"] = map[string]any{"owner": i.Owner, "name": i.Application, "namespace": i.Namespace, "deployment": d.Name, "isSysApp": true}
	lists := map[schema.GroupVersionResource]string{}
	for _, kind := range []string{"AppCapabilitySet", "AppAccessPolicy", "AppAccessRequest"} {
		gvr, _ := meta.UnsafeGuessKindToResource(schema.GroupVersionKind{Group: Group, Version: Version, Kind: kind})
		lists[gvr] = kind + "List"
	}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), lists, src)
	dc.PrependReactor("create", "*", func(act kt.Action) (bool, runtime.Object, error) {
		o := act.(kt.CreateAction).GetObject().(*unstructured.Unstructured)
		o.SetUID(types.UID("new-" + o.GetName()))
		return false, nil, nil
	})
	r := Registry{Client: k, Dynamic: dc}
	a, digest, err := r.Platform(ctx, control.UID)
	require.NoError(t, err)
	guard := &reg.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: GuardName, Annotations: a.Pins(control.UID, digest)}, Webhooks: []reg.ValidatingWebhook{{Name: "objects.access.olares.io"}}}
	require.NoError(t, k.Tracker().Add(guard))
	a, err = r.Guarded(ctx, control.UID)
	require.NoError(t, err)
	set, policy := desktopObjects(t)
	require.True(t, a.release(ctx, r, set))
	require.False(t, a.release(ctx, r, policy))
	_, err = applyRelease(t, r, a, SystemRelease{Set: set, Policy: policy}, nil)
	require.NoError(t, err)
	set, err = r.Read(ctx, "appcapabilitysets", set.GetName())
	require.NoError(t, err)
	policy, err = r.Read(ctx, "appaccesspolicies", policy.GetName())
	require.NoError(t, err)
	require.True(t, a.release(ctx, r, set))
	require.True(t, a.release(ctx, r, policy))
	dc.PrependReactor("list", "*", func(act kt.Action) (bool, runtime.Object, error) {
		l := &unstructured.UnstructuredList{}
		l.SetAPIVersion(Group + "/" + Version)
		l.SetKind(lists[act.GetResource()])
		l.SetResourceVersion("1")
		for _, o := range []*unstructured.Unstructured{set, policy} {
			if l.GetKind() == o.GetKind()+"List" {
				l.Items = append(l.Items, *o)
			}
		}
		return true, l, nil
	})
	req := admission.AdmissionRequest{Namespace: i.Namespace, Resource: metav1.GroupVersionResource{Resource: "pods"}}
	a, err = r.Admission(ctx, control.UID, req)
	require.NoError(t, err)
	w := a.Fences[i.Namespace].Workloads
	require.Len(t, w, 1)
	require.Equal(t, i, w[0].Instance)
	require.EqualValues(t, "rc", w[0].CreatorUID)
	require.Equal(t, []types.UID{"rs"}, w[0].ReplicaSets)
	req.Namespace = t0.Namespace
	a, err = r.Admission(ctx, control.UID, req)
	require.NoError(t, err)
	require.EqualValues(t, "sc", a.Fences[t0.Namespace].Workloads[0].CreatorUID)
	pin, err := PublishedReceiver(set)
	require.NoError(t, err)
	require.Equal(t, t0.Pin(), pin.Pin())
	bad := set.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(bad.Object, "replaced", "status", "publication", "receiver", "accountUID"))
	require.False(t, a.release(ctx, r, bad))
	require.NoError(t, k.Tracker().Add(&apps.StatefulSet{ObjectMeta: d.ObjectMeta}))
	req.Namespace = i.Namespace
	a, err = r.Admission(ctx, control.UID, req)
	require.NoError(t, err)
	require.False(t, a.Fences[i.Namespace].Workloads[0].Instance.complete())
	require.NoError(t, k.CoreV1().ServiceAccounts(Namespace).Delete(ctx, Executor, metav1.DeleteOptions{}))
	account(Namespace, Executor, "replacement")
	_, err = r.Guarded(ctx, control.UID)
	require.ErrorContains(t, err, "unbound access guard")
}

func TestBootstrapLauncherIdentity(t *testing.T) {
	const ns = "user-space-alice"
	sa := &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "bytetrade-controller", Namespace: ns, UID: "account"}}
	sts := &apps.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "bfl", Namespace: ns, UID: "workload", Annotations: map[string]string{
		"username": "alice", "meta.helm.sh/release-name": "launcher-alice", "meta.helm.sh/release-namespace": ns,
	}}}
	sts.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "bfl"}}
	sts.Spec.Template.Labels = sts.Spec.Selector.MatchLabels
	sts.Spec.Template.Spec.ServiceAccountName = sa.Name
	sts.Spec.Template.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
	source := map[string]string{"namespaceType": "UserSpace", "application": "bfl", "serviceAccount": sa.Name}
	for _, tc := range []struct {
		name   string
		mutate func(*apps.StatefulSet)
	}{
		{"owned", nil},
		{"foreign release", func(s *apps.StatefulSet) { s.Annotations["meta.helm.sh/release-name"] = "launcher-bob" }},
		{"foreign owner", func(s *apps.StatefulSet) { s.Annotations["username"] = "bob" }},
		{"wrong namespace", func(s *apps.StatefulSet) { s.Annotations["meta.helm.sh/release-namespace"] = "user-space-bob" }},
		{"unmeshed", func(s *apps.StatefulSet) { s.Spec.Template.Annotations = nil }},
		{"wrong account", func(s *apps.StatefulSet) { s.Spec.Template.Spec.ServiceAccountName = "default" }},
		{"host network", func(s *apps.StatefulSet) { s.Spec.Template.Spec.HostNetwork = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := sts.DeepCopy()
			if tc.mutate != nil {
				tc.mutate(live)
			}
			r := Registry{Client: fake.NewClientset(sa, live), Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{Applications: "ApplicationList"})}
			got, err := r.Source(t.Context(), ns, "namespace", source)
			require.NoError(t, err)
			if tc.mutate != nil {
				require.Empty(t, got.Instance.WorkloadUID)
				return
			}
			require.Equal(t, "alice", got.Instance.Owner)
			require.Equal(t, sts.UID, got.Instance.InstallationUID)
			require.Equal(t, sts.UID, got.Instance.WorkloadUID)
			require.Equal(t, sa.UID, got.Instance.AccountUID)
		})
	}
}

func TestWizardSource(t *testing.T) {
	const ns = "user-space-alice"
	src := map[string]string{"namespaceType": "UserSpace", "application": "wizard", "serviceAccount": "bfl-wizard"}
	sa := &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "bfl-wizard", Namespace: ns, UID: "account"}}
	for _, rel := range []string{"wizard", "wizard-alice", "wizard-bob", ""} {
		d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "wizard", UID: "work", Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": rel, "meta.helm.sh/release-namespace": ns}}}
		d.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": "wizard"}}
		d.Spec.Template.Labels = d.Spec.Selector.MatchLabels
		d.Spec.Template.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
		d.Spec.Template.Spec.ServiceAccountName = sa.Name
		r := Registry{Client: fake.NewClientset(d, sa), Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{Applications: "ApplicationList"})}
		w, err := r.Source(t.Context(), ns, "tenant", src)
		require.NoError(t, err)
		if rel == "wizard" || rel == "wizard-alice" {
			require.Equal(t, sa.UID, w.Instance.AccountUID)
			require.Equal(t, d.UID, w.Instance.WorkloadUID)
			require.Equal(t, "alice", w.Instance.Owner)
		} else {
			require.Empty(t, w.Instance.WorkloadUID)
		}
	}
}
