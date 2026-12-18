package projection

import (
	"fmt"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestRouteRequestEvents(t *testing.T) {
	filter := meshRequestEvents()
	request := func(outcome, phase string) *unstructured.Unstructured {
		obj := &unstructured.Unstructured{Object: map[string]any{}}
		if outcome != "" {
			require.NoError(t, unstructured.SetNestedField(obj.Object, outcome, "status", "decision", "outcome"))
		}
		if phase != "" {
			require.NoError(t, unstructured.SetNestedField(obj.Object, phase, "status", "issuance", "phase"))
		}
		return obj
	}
	pending, approved := request("", ""), request("Approved", "")
	reserved, bound := request("Approved", "Reserved"), request("Approved", "Bound")
	require.False(t, filter.Create(event.CreateEvent{Object: pending}))
	require.True(t, filter.Create(event.CreateEvent{Object: bound}))
	update := func(a, b *unstructured.Unstructured) bool {
		return filter.Update(event.UpdateEvent{ObjectOld: a, ObjectNew: b})
	}
	require.False(t, update(pending, approved))
	require.False(t, update(approved, reserved))
	require.False(t, update(pending, request("Denied", "")))
	require.True(t, update(reserved, bound))
	require.True(t, update(bound, request("Withdrawn", "Bound")))
	require.True(t, update(bound, request("Approved", "Revoked")))
	require.True(t, update(bound, pending))
	require.True(t, filter.Delete(event.DeleteEvent{Object: bound}))
}

func TestLoadInstallation(t *testing.T) {
	n := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: access.Namespace, UID: "pin", Annotations: map[string]string{}}}
	for _, bad := range []string{"null", "{", "{\"os-app-access\":\"id/true\"}", "{\"test\":\"/false\"}", "{\"test\":\"x/true\",\"test\":\"y/false\"}", "{\"ns\":\"id/invalid\"}"} {
		n.Annotations[access.NamespacesKey] = bad
		_, _, err := access.Scope(n, "pin")
		require.ErrorContains(t, err, "invalid handoff")
	}
	n.UID = "replaced"
	_, _, err := access.Scope(n, "pin")
	require.ErrorContains(t, err, "unavailable")
}

func nativeRuntime(t *testing.T, h Handoff) (*runtimeController, *fake.Clientset) {
	t.Helper()
	n := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: access.Namespace, UID: "pin", Annotations: map[string]string{access.NamespacesKey: fmt.Sprintf("{%q:%q}", h.Name, string(h.UID)+"/true")}}}
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: h.Name, UID: h.UID}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	k := fake.NewClientset(n, ns)
	for _, role := range access.WriterRoles() {
		require.NoError(t, k.Tracker().Add(&core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: role.Name, Namespace: access.Namespace, UID: types.UID(role.Name)}}))
	}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{{Group: access.Group, Version: access.Version, Resource: "appcapabilitysets"}: "AppCapabilitySetList", {Group: access.Group, Version: access.Version, Resource: "appaccesspolicies"}: "AppAccessPolicyList", {Group: access.Group, Version: access.Version, Resource: "appaccessrequests"}: "AppAccessRequestList"})
	dc.PrependReactor("list", "*", func(act kt.Action) (bool, runtime.Object, error) {
		l := &unstructured.UnstructuredList{}
		l.SetResourceVersion("1")
		l.SetAPIVersion(access.Group + "/" + access.Version)
		l.SetKind("List")
		return true, l, nil
	})
	r := access.Registry{Client: k, Dynamic: dc}
	a, digest, err := r.Platform(t.Context(), n.UID)
	require.NoError(t, err)
	guard, err := a.Registration([]byte("fixture-ca"), n.UID, digest)
	require.NoError(t, err)
	require.NoError(t, k.Tracker().Add(guard))
	return &runtimeController{uid: n.UID, executor: types.UID(access.Executor), registry: r}, k
}

func TestExpiryReschedule(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	i := Installation{}
	require.Equal(t, 5*time.Minute, i.recheck(now))
	i.EvidenceUntil = now.Add(30 * time.Second)
	require.Equal(t, 30*time.Second, i.recheck(now))
	req := new(unstructured.Unstructured)
	req.SetUID(types.UID("req"))
	require.NoError(t, unstructured.SetNestedField(req.Object, now.Add(time.Second).Format(time.RFC3339), "spec", "expiresAt"))
	i.Registrations = []Registration{{Request: req}}
	require.Equal(t, time.Second, i.recheck(now))
	require.Equal(t, 29*time.Second, i.recheck(now.Add(time.Second)))
}

func TestRuntimeSnapshotSafety(t *testing.T) {
	ctx := t.Context()
	h, _, _ := inventory(t)
	c, k := nativeRuntime(t, h)
	c.dispatch = make(chan event.GenericEvent, 1)
	audit, err := c.Reconcile(ctx, reconcile.Request{})
	require.NoError(t, err)
	require.Positive(t, audit.RequeueAfter)
	require.LessOrEqual(t, audit.RequeueAfter, 30*time.Second)
	require.Len(t, c.dispatch, 1)
	job := <-c.dispatch
	require.Equal(t, h.Name, job.Object.GetNamespace())
	key := meshKey(h.Name, access.Executor)
	_, err = c.Reconcile(ctx, key)
	require.ErrorContains(t, err, "mesh-inbound")
	transport := meshIngress(h.Name)
	transport.Labels = map[string]string{"app.kubernetes.io/managed-by": access.Executor, "access.olares.io/network-uid": string(h.UID)}
	transport.Annotations = map[string]string{"access.olares.io/network-installation": string(c.uid)}
	transport.UID = "network"
	require.NoError(t, k.Tracker().Add(&transport))
	result, err := c.Reconcile(ctx, key)
	require.NoError(t, err)
	require.Zero(t, result.RequeueAfter, "audit scheduling belongs to the index")
	for _, action := range k.Actions() {
		if action.GetResource().Resource == "networkpolicies" {
			require.Equal(t, "list", action.GetVerb())
		}
	}
	// A valid mesh-inbound does not neutralize another NP's permissive ingress.
	overlap := transport.DeepCopy()
	overlap.Name = "unexpected"
	overlap.UID = "overlap"
	overlap.Spec.Ingress[0].Ports = nil
	require.NoError(t, k.Tracker().Add(overlap))
	_, err = c.Reconcile(ctx, key)
	require.ErrorContains(t, err, "overlapping mesh ingress")
	require.NoError(t, k.NetworkingV1().NetworkPolicies(h.Name).Delete(ctx, overlap.Name, metav1.DeleteOptions{}))
	_, err = c.Reconcile(ctx, key)
	require.NoError(t, err)
	require.NoError(t, k.CoreV1().Namespaces().Delete(ctx, access.Namespace, metav1.DeleteOptions{}))
	_, err = c.Reconcile(ctx, key)
	require.Error(t, err)
}

func TestGuardDriftStopsPublicationButAllowsBoundWithdrawals(t *testing.T) {
	ctx := t.Context()
	h, _, _ := inventory(t)
	c, k := nativeRuntime(t, h)
	c.dispatch = make(chan event.GenericEvent, 1)
	_, err := c.Reconcile(ctx, reconcile.Request{})
	require.NoError(t, err)
	client := k.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	guard, err := client.Get(ctx, access.GuardName, metav1.GetOptions{})
	require.NoError(t, err)
	broken := guard.DeepCopy()
	broken.Webhooks = broken.Webhooks[:1]
	_, err = client.Update(ctx, broken, metav1.UpdateOptions{})
	require.NoError(t, err)
	_, err = c.Reconcile(ctx, meshKey(h.Name, access.Executor))
	require.ErrorIs(t, err, access.ErrGuardDrift)
	req := admission.AdmissionRequest{Operation: admission.Delete, Namespace: h.Name, Resource: metav1.GroupVersionResource{Group: policyGroup, Resource: "authorizationpolicies", Version: "v1alpha1"}, UserInfo: auth.UserInfo{Username: "system:serviceaccount:" + access.Namespace + ":" + access.Executor, UID: string(c.executor)}}
	a, err := c.registry.Admission(ctx, c.uid, req)
	require.NoError(t, err)
	require.True(t, a.WithdrawOnly())
	require.True(t, a.Admit(ctx, c.registry, req, time.Now()))
	req.UserInfo.UID = "replaced"
	require.False(t, a.Admit(ctx, c.registry, req, time.Now()))
	req.UserInfo.UID = string(c.executor)
	req.Operation = admission.Update
	require.False(t, a.Admit(ctx, c.registry, req, time.Now()))
	_, err = c.registry.Admission(ctx, c.uid, req)
	require.ErrorIs(t, err, access.ErrGuardDrift)
	broken.Annotations[access.Group+"/"+access.Executor] = "replaced"
	_, err = client.Update(ctx, broken, metav1.UpdateOptions{})
	require.NoError(t, err)
	_, err = c.authority(ctx)
	require.ErrorContains(t, err, "unbound access guard")
	_, err = client.Update(ctx, guard, metav1.UpdateOptions{})
	require.NoError(t, err)
	a, err = c.authority(ctx)
	require.NoError(t, err)
	require.False(t, a.WithdrawOnly())
}
