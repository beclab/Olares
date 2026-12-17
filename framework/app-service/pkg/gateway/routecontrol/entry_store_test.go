package routecontrol

import (
	"encoding/json"
	"testing"
	"time"

	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func entryCondition(key string) map[string]any {
	return map[string]any{"type": key, "status": "True", "observedGeneration": int64(1)}
}

func acknowledgeEntry(o *unstructured.Unstructured, section string) {
	o.SetGeneration(1)
	o.SetUID(types.UID(o.GetName()))
	field, ref := "ancestors", "ancestorRef"
	if o.GetKind() == "HTTPRoute" {
		field, ref = "parents", "parentRef"
	}
	o.Object["status"] = map[string]any{field: []any{map[string]any{
		"controllerName": "gateway.envoyproxy.io/gatewayclass-controller",
		ref:              map[string]any{"namespace": "os-gateway", "name": "app-gateway", "sectionName": section},
		"conditions":     []any{entryCondition("Accepted"), entryCondition("ResolvedRefs")},
	}}}
}

func gatewayObjects() []client.Object {
	gw := new(unstructured.Unstructured)
	gw.SetGroupVersionKind(gatewayGVK)
	gw.SetNamespace("os-gateway")
	gw.SetName("app-gateway")
	gw.SetGeneration(1)
	var listeners, status []any
	objects := []client.Object{gw}
	for j, section := range []string{"l4-mtls", "l4-authz"} {
		certs := []any{map[string]any{"name": "olares-l4-agw-mtls"}}
		listeners = append(listeners, map[string]any{"name": section, "port": []int64{8443, 9444}[j], "protocol": "HTTPS",
			"allowedRoutes": map[string]any{
				"kinds":      []any{map[string]any{"kind": "HTTPRoute", "group": "gateway.networking.k8s.io"}},
				"namespaces": map[string]any{"from": "Selector", "selector": map[string]any{"matchLabels": map[string]any{entryNamespaceLabel: "true"}}},
			},
			"tls": map[string]any{"mode": "Terminate", "certificateRefs": certs}})
		status = append(status, map[string]any{"name": section, "conditions": []any{entryCondition("Programmed"), entryCondition("ResolvedRefs")}})
		p := new(unstructured.Unstructured)
		p.SetGroupVersionKind(securityPolicyGVK.GroupVersion().WithKind("ClientTrafficPolicy"))
		p.SetNamespace("os-gateway")
		p.SetName([]string{"app-gateway-l4-entry-mtls", "app-gateway-l4-authz-mtls"}[j])
		p.Object["spec"] = map[string]any{
			"targetRef": map[string]any{"name": "app-gateway", "kind": "Gateway", "group": gatewayGVK.Group, "sectionName": section},
			"headers": map[string]any{"earlyRequestHeaders": map[string]any{
				"remove":        []any{"x-bfl-user", "x-caller-user", "x-caller-appid", "x-olares-caller-jwt"},
				"removeOnMatch": []any{map[string]any{"type": "Prefix", "value": "remote-"}, map[string]any{"type": "Prefix", "value": "authelia-"}}}},
			"tls": map[string]any{"alpnProtocols": []any{"http/1.1"}, "clientValidation": map[string]any{
				"mode": "RequireAndVerify", "caCertificateRefs": certs,
				"subjectAltNames": map[string]any{"dnsNames": []any{map[string]any{"type": "Exact", "value": "l4-bfl-proxy.entry.client"}}},
			}},
		}
		acknowledgeEntry(p, section)
		objects = append(objects, p)
	}
	gw.Object["spec"] = map[string]any{"listeners": listeners}
	gw.Object["status"] = map[string]any{"listeners": status, "conditions": []any{entryCondition("Programmed")}}
	return objects
}

func TestEntryClientPolicyDrift(t *testing.T) {
	for _, edit := range []func(*unstructured.Unstructured){
		func(p *unstructured.Unstructured) { p.SetGeneration(2) },
		func(p *unstructured.Unstructured) {
			unstructured.RemoveNestedField(p.Object, "spec", "tls", "clientValidation", "subjectAltNames")
		},
		func(p *unstructured.Unstructured) {
			unstructured.RemoveNestedField(p.Object, "spec", "tls", "clientValidation", "mode")
		},
		func(p *unstructured.Unstructured) {
			unstructured.RemoveNestedField(p.Object, "spec", "headers", "earlyRequestHeaders", "removeOnMatch")
		},
		func(p *unstructured.Unstructured) {
			unstructured.RemoveNestedField(p.Object, "spec", "targetRef", "sectionName")
		},
	} {
		objects := gatewayObjects()
		edit(objects[2].(*unstructured.Unstructured))
		c := fake.NewClientBuilder().WithObjects(objects...).Build()
		require.NoError(t, entryGatewayReady(t.Context(), c, false))
		require.Error(t, entryGatewayReady(t.Context(), c, true))
	}
}

func receiverGrant() *unstructured.Unstructured {
	o := new(unstructured.Unstructured)
	o.SetGroupVersionKind(referenceGrantGVK)
	o.SetName("entry-auth-user-space-alice")
	o.SetNamespace("os-framework")
	o.SetUID("grant")
	o.Object["spec"] = map[string]any{
		"from": []any{
			map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "namespace": "user-space-alice"},
			map[string]any{"group": "gateway.envoyproxy.io", "kind": "SecurityPolicy", "namespace": "user-space-alice"},
		},
		"to": []any{map[string]any{"group": "", "kind": "Service", "name": "authelia-backend"}},
	}
	return o
}

func TestEntryRequiresReceiverConsent(t *testing.T) {
	check := func(o *unstructured.Unstructured) error {
		c := fake.NewClientBuilder().WithObjects(o).Build()
		return verifyEntryGrant(t.Context(), c, "user-space-alice", "grant")
	}
	require.NoError(t, check(receiverGrant()))
	for _, edit := range []func(*unstructured.Unstructured){
		func(o *unstructured.Unstructured) { o.SetNamespace("other") },
		func(o *unstructured.Unstructured) { o.SetUID("recreated") },
		func(o *unstructured.Unstructured) {
			o.SetFinalizers([]string{"example.org/drain"})
			now := metav1.Now()
			o.SetDeletionTimestamp(&now)
		},
		func(o *unstructured.Unstructured) {
			o.Object["spec"].(map[string]any)["from"].([]any)[1].(map[string]any)["namespace"] = "user-space-bob"
		},
		func(o *unstructured.Unstructured) {
			delete(o.Object["spec"].(map[string]any)["to"].([]any)[0].(map[string]any), "name")
		},
	} {
		o := receiverGrant()
		edit(o)
		require.Error(t, check(o))
	}
}

func TestEntryPublicationAndWithdrawal(t *testing.T) {
	t.Setenv("TRAFFIC_ENTRY_UID", "pin")
	ctx := t.Context()
	r, b := entryFixture()
	plan, err := b.compile(r, time.Now())
	require.NoError(t, err)
	service := func(ns, name string, uid types.UID, port int32) *core.Service {
		return &core.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, UID: uid}, Spec: core.ServiceSpec{Selector: map[string]string{"app": name}, Ports: []core.ServicePort{{Protocol: "TCP", Port: port}}}}
	}
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: r.Namespace, UID: b.NamespaceUID, Labels: map[string]string{entryNamespaceLabel: "true"}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	data, err := json.Marshal(b)
	require.NoError(t, err)
	record := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-app-access", UID: "pin"}}
	grant := receiverGrant()
	grant.SetAnnotations(map[string]string{"access.olares.io/" + string(r.UID): string(data), "access.olares.io/installation": "pin"})
	target := service(r.Namespace, "edge-desktop", b.ServiceUID, 80)
	objects := append(gatewayObjects(), r, record, ns, target, grant, service("os-framework", "authelia-backend", b.AuthUID, 9091))
	scheme := testScheme(t)
	require.NoError(t, iam.AddToScheme(scheme))
	user := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: b.Owner, UID: b.OwnerUID, Annotations: map[string]string{"bytetrade.io/zone": b.Zone}}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(r).WithObjects(objects...).WithObjects(user).Build()
	reconciler := SharedRouteReconciler{Client: c}
	step := func(want metav1.ConditionStatus) {
		t.Helper()
		res, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(r)})
		require.NoError(t, err)
		require.Positive(t, res.RequeueAfter)
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(r), r))
		require.Equal(t, want, r.Status.Conditions[0].Status)
	}
	read := func(o *unstructured.Unstructured) *unstructured.Unstructured {
		t.Helper()
		got := o.DeepCopy()
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), got))
		return got
	}
	ack := func(o *unstructured.Unstructured, section string) {
		t.Helper()
		live := read(o)
		acknowledgeEntry(live, section)
		require.NoError(t, c.Update(ctx, live))
	}
	step(metav1.ConditionFalse)
	require.NotContains(t, mustHTTPRouteFirstRule(t, read(plan.business)), "backendRefs")
	ack(plan.auth, authSection)
	step(metav1.ConditionFalse)
	require.NotContains(t, mustHTTPRouteFirstRule(t, read(plan.business)), "backendRefs")
	ack(plan.policy, businessSection)
	step(metav1.ConditionFalse)
	require.Contains(t, mustHTTPRouteFirstRule(t, read(plan.business)), "backendRefs")
	ack(plan.business, businessSection)
	step(metav1.ConditionTrue)
	require.Equal(t, desktopReady, r.Status.Conditions[0].Reason)
	before := read(plan.business).GetResourceVersion()
	step(metav1.ConditionTrue)
	require.Equal(t, before, read(plan.business).GetResourceVersion())
	_, err = reconcileEntry(ctx, c, r, "pin", b.Until)
	require.Error(t, err)
	require.True(t, apierrors.IsNotFound(c.Get(ctx, client.ObjectKeyFromObject(plan.business), plan.business.DeepCopy())))
	read(plan.policy)
	foreign := plan.auth.DeepCopy()
	foreign.SetOwnerReferences(nil)
	_, err = syncEntry(ctx, c, foreign, authSection, true)
	require.Error(t, err)
	for range 2 {
		_, err = reconcileEntry(ctx, c, r, "pin", b.Until)
		require.Error(t, err)
	}
	for _, obj := range []*unstructured.Unstructured{plan.auth, plan.policy} {
		require.True(t, apierrors.IsNotFound(c.Get(ctx, client.ObjectKeyFromObject(obj), obj.DeepCopy())))
	}
	require.NoError(t, c.Delete(ctx, target))
	target.UID = "replacement"
	target.ResourceVersion = ""
	require.NoError(t, c.Create(ctx, target))
	_, err = entryDependencies(ctx, c, r, "pin", time.Now())
	require.ErrorContains(t, err, "unbound Entry service")
}

func TestEntryNeverAdoptsLegacyObject(t *testing.T) {
	r, b := entryFixture()
	p, err := b.compile(r, time.Now())
	require.NoError(t, err)
	old := p.business.DeepCopy()
	old.SetUID("existing")
	old.SetLabels(nil)
	c := fake.NewClientBuilder().WithObjects(old).Build()
	for _, remove := range []bool{false, true} {
		_, err := syncEntry(t.Context(), c, p.business, businessSection, remove)
		require.ErrorContains(t, err, "foreign")
		require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(old), old))
		require.Equal(t, types.UID("existing"), old.GetUID())
	}
}

func TestEntryRejectsUnrestrictedNamespaceAttachment(t *testing.T) {
	objects := gatewayObjects()
	gw := objects[0].(*unstructured.Unstructured)
	listeners, _, _ := unstructured.NestedSlice(gw.Object, "spec", "listeners")
	require.NoError(t, unstructured.SetNestedField(listeners[0].(map[string]any), "All", "allowedRoutes", "namespaces", "from"))
	require.NoError(t, unstructured.SetNestedSlice(gw.Object, listeners, "spec", "listeners"))
	c := fake.NewClientBuilder().WithObjects(objects...).Build()
	require.ErrorContains(t, entryGatewayReady(t.Context(), c, true), "unavailable Entry listener")
}
