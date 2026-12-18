package access

import (
	"testing"
	"time"

	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
)

func TestAuthority(t *testing.T) {
	ctx := t.Context()
	r, k, dc := testRegistry(t)
	app, receipt, now := applicationFixture(t)
	release := desktopRelease(t)
	release.Set.SetUID("")
	release.Policy.SetUID("")
	_, receiver := receiverFixture()
	for _, obj := range []runtime.Object{&receiver.Service, &receiver.Account} {
		require.NoError(t, k.Tracker().Add(obj))
	}
	work := func(i Instance, name string, labels map[string]string) *apps.Deployment {
		d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: i.Namespace, UID: i.WorkloadUID}}
		d.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
		d.Spec.Template.Labels = labels
		d.Spec.Template.Spec.ServiceAccountName = i.Account
		require.NoError(t, k.Tracker().Add(d))
		return d
	}
	work(app.Target.Instance, app.Target.Service, app.Target.Selector)
	app.Target.InstallationUID = app.Target.WorkloadUID
	app.Source.NamespaceType = ""
	i := app.Source
	for _, instance := range []Instance{i, app.Target.Instance} {
		require.NoError(t, k.Tracker().Add(&core.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: instance.Namespace, UID: instance.NamespaceUID, Labels: map[string]string{"bytetrade.io/ns-owner": i.Owner},
		}}))
	}
	dep := work(i, i.Application, map[string]string{"app": i.Application})
	require.NoError(t, k.Tracker().Add(&core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: i.Account, Namespace: i.Namespace, UID: i.AccountUID}}))
	src := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"name": i.Application, "namespace": i.Namespace, "owner": i.Owner, "deployment": dep.Name}}}
	src.SetGroupVersionKind(Applications.GroupVersion().WithKind("Application"))
	src.SetName(appapi.AppResourceName(i.Application, i.Namespace))
	src.SetUID(i.InstallationUID)
	src.SetAnnotations(map[string]string{AccountKey: string(i.AccountUID), WorkloadKey: string(i.WorkloadUID)})
	require.NoError(t, dc.Tracker().Add(src))
	a := Authority{Writers: WriterGuard{}, Fences: map[string]Fence{
		i.Namespace:          {UID: i.NamespaceUID},
		app.Target.Namespace: {UID: app.Target.NamespaceUID, Mesh: true},
	}}
	for _, role := range WriterRoles() {
		a.Writers[role.Name] = types.UID(role.Name)
	}
	a.Writers[Executor] = receipt.ApproverUID
	admit := func(writer, sub string, obj, old *unstructured.Unstructured) bool {
		t.Helper()
		resource := map[string]string{"AppCapabilitySet": "appcapabilitysets", "AppAccessRequest": "appaccessrequests", "AppAccessPolicy": "appaccesspolicies"}[obj.GetKind()]
		req := admission.AdmissionRequest{Operation: admission.Create, Namespace: Namespace, Name: obj.GetName(), Resource: metav1.GroupVersionResource{Group: Group, Version: Version, Resource: resource}, SubResource: sub}
		req.UserInfo.Username = "system:serviceaccount:" + Namespace + ":" + writer
		req.UserInfo.UID = string(a.Writers[writer])
		if writer == "admin" {
			req.UserInfo.Username = "system:admin"
			req.UserInfo.Groups = []string{"system:masters"}
		}
		req.Object.Raw, _ = obj.MarshalJSON()
		if old != nil {
			req.Operation = admission.Update
			req.OldObject.Raw, _ = old.MarshalJSON()
		}
		return a.Admit(ctx, r, req, now)
	}
	require.True(t, admit("admin", "", release.Set, nil))
	require.False(t, admit("admin", "", release.Policy, nil))
	a.Fences[app.Target.Namespace] = Fence{UID: app.Target.NamespaceUID}
	require.False(t, admit("admin", "", release.Set, nil))
	a.Fences[app.Target.Namespace] = Fence{UID: app.Target.NamespaceUID, Mesh: true}
	require.True(t, admit("admin", "", release.Set, nil))
	require.False(t, admit(Registrar, "", release.Set, nil))
	require.False(t, admit("admin", "", release.Policy, nil))
	bad := release.Set.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(bad.Object, "other", "spec", "target", "service"))
	require.False(t, admit("admin", "", bad, nil))
	live, err := applyRelease(t, r, a, release, func() { require.True(t, admit("admin", "", release.Policy, nil)) })
	require.NoError(t, err)
	require.True(t, admit("admin", "", live.Set, live.Set))
	revoked := live.Policy.DeepCopy()
	require.True(t, admit("admin", "", revoked, live.Policy))
	require.NoError(t, unstructured.SetNestedField(revoked.Object, "Revoked", "spec", "desiredState"))
	require.True(t, admit("admin", "", revoked, live.Policy))
	require.NoError(t, unstructured.SetNestedField(revoked.Object, "Verified", "status", "phase"))
	require.False(t, admit(Executor, "status", revoked, live.Policy))
	require.False(t, admit(Executor, "status", revoked, revoked))
	require.NoError(t, unstructured.SetNestedField(revoked.Object, "Revoked", "status", "phase"))
	require.True(t, admit(Executor, "status", revoked, revoked))

	app.Set = live.Set
	receipt.Scope, err = app.Scope()
	require.NoError(t, err)
	pending := app.Request.DeepCopy()
	delete(pending.Object, "status")
	pending.SetUID("")
	require.True(t, admit(Registrar, "", pending, nil))
	now = now.Add(24 * time.Hour)
	require.False(t, admit(Registrar, "", pending, nil))
	now = now.Add(-24 * time.Hour)
	require.NoError(t, k.Tracker().Add(&apps.StatefulSet{ObjectMeta: dep.ObjectMeta}))
	require.False(t, admit(Registrar, "", pending, nil))
	require.NoError(t, k.AppsV1().StatefulSets(i.Namespace).Delete(ctx, dep.Name, metav1.DeleteOptions{}))
	pending.SetUID(app.Request.GetUID())
	require.False(t, admit("admin", "status", app.Request, pending))
	require.NoError(t, dc.Tracker().Add(pending))
	require.NoError(t, r.approve(ctx, app, receipt, receipt.ApproverUID, now))
	app.Request, err = r.Read(ctx, "appaccessrequests", pending.GetName())
	require.NoError(t, err)
	require.False(t, admit("admin", "status", app.Request, pending))
	a.approvalMode = "automatic"
	require.False(t, admit("admin", "status", app.Request, pending))
	require.False(t, admit(Executor, "status", app.Request, pending))
	a.approvalMode = "manual"
	require.False(t, admit(Executor, "status", app.Request, pending))
	require.True(t, admit("admin", "status", app.Request, pending))
	// A valid receipt cannot be used after the tenant binding changes.
	ns, err := k.CoreV1().Namespaces().Get(ctx, i.Namespace, metav1.GetOptions{})
	require.NoError(t, err)
	ns.Labels["bytetrade.io/ns-owner"] = "mallory"
	ns, err = k.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.False(t, admit("admin", "status", app.Request, pending))
	ns.Labels["bytetrade.io/ns-owner"] = i.Owner
	_, err = k.CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{})
	require.NoError(t, err)
	reserved := app.Request.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(reserved.Object, "Reserved", "status", "issuance", "phase"))
	require.False(t, admit("admin", "status", reserved, app.Request))
	require.False(t, admit(Executor, "status", reserved, pending))
	require.True(t, admit(Executor, "status", reserved, app.Request))
	require.False(t, admit(Executor, "status", reserved, reserved))
	forged := reserved.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(forged.Object, "Bound", "status", "issuance", "phase"))
	require.NoError(t, unstructured.SetNestedField(forged.Object, "invented", "status", "issuance", "policyUID"))
	require.False(t, admit(Executor, "status", forged, reserved))
	issued, err := app.Issue(receipt, receipt.ApproverUID, now, nil)
	require.NoError(t, err)
	require.False(t, admit(Executor, "", issued, nil))
	_, err = r.status(ctx, "appaccessrequests", app.Request, "issuance", map[string]any{"phase": "Reserved"})
	require.NoError(t, err)
	require.True(t, admit(Executor, "", issued, nil))
	require.False(t, admit("admin", "", issued, nil))
	issued.SetName("different")
	require.False(t, admit(Executor, "", issued, nil))
	a.Writers[Executor] = "replaced"
	require.False(t, admit("admin", "status", app.Request, pending))
	pending = app.Request.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(app.Request.Object, "Withdrawn", "status", "decision", "outcome"))
	require.False(t, admit(Executor, "status", app.Request, pending))
	require.True(t, admit("admin", "status", app.Request, pending))
	require.NoError(t, unstructured.SetNestedField(app.Request.Object, "tampered", "status", "decision", "receiptRef"))
	require.False(t, admit("admin", "status", app.Request, pending))
}
