package access

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestApprovedBindingProjectsAndWithdrawsOnIdentityDrift(t *testing.T) {
	c, u := bindingFixture(t, RouteModeDirect)
	ctx := context.Background()
	b, err := readBinding(u)
	require.NoError(t, err)
	// First pass only records the deletion hook.
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	require.NoError(t, b.resolve(ctx, c))
	plan, err := CompilePolicy(revoked(b.policy), true)
	require.NoError(t, err)
	mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
	// The route exists but does not grant access before Linkerd accepts it.
	if err := ReconcileAccessPolicy(ctx, c, u, true); err == nil {
		t.Fatal("unobserved route was considered ready")
	}
	mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
	observeRoute(t, c, b.policy.Namespace, plan.HTTPRouteName, "policy.linkerd.io", "Server", b.policy.Namespace, plan.ServerName, "")
	receiver := mustObject(t, c, routeGVK, b.policy.Namespace, plan.HTTPRouteName)
	parents, _, _ := unstructured.NestedSlice(receiver.Object, "status", "parents")
	parents[0].(map[string]any)["controllerName"] = "gateway.envoyproxy.io/gatewayclass-controller"
	require.NoError(t, unstructured.SetNestedSlice(receiver.Object, parents, "status", "parents"))
	require.NoError(t, c.Update(ctx, receiver))
	if err := ReconcileAccessPolicy(ctx, c, u, true); err == nil {
		t.Fatal("accepted Server status from the Gateway controller")
	}
	mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
	observeRoute(t, c, b.policy.Namespace, plan.HTTPRouteName, "policy.linkerd.io", "Server", b.policy.Namespace, plan.ServerName, "")
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	mustObject(t, c, authzGVK(), b.policy.Namespace, plan.AuthorizationPolicyName)
	// The application publisher can finish L7 authorization without writing a
	// native policy. Only the independent worker opens the bound path.
	assertAccessTransport(t, c, b, false)
	require.NoError(t, SyncAccessTransports(ctx, c))
	require.NoError(t, b.resolve(ctx, c))
	assertAccessTransport(t, c, b, true)
	authnGVK := schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "MeshTLSAuthentication"}
	legacyAuthn := mustObject(t, c, authnGVK, b.policy.Namespace, plan.MeshTLSAuthName)
	legacyAuthn.Object["spec"] = map[string]any{"identities": []any{"caller.source-ns.serviceaccount.identity.linkerd.cluster.local"}}
	require.NoError(t, c.Update(ctx, legacyAuthn))
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	migrated := mustObject(t, c, authnGVK, b.policy.Namespace, plan.MeshTLSAuthName)
	want := map[string]any{"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "namespace": "source-ns", "name": "caller"}}}
	if !reflect.DeepEqual(migrated.Object["spec"], want) {
		t.Fatalf("expected legacy identity to be replaced in the existing authentication: %v", migrated.Object["spec"])
	}
	sa := mustObject(t, c, corev1.SchemeGroupVersion.WithKind("ServiceAccount"), "source-ns", "caller")
	require.NoError(t, c.Delete(ctx, sa))
	sa.SetResourceVersion("")
	sa.SetUID("different-account")
	require.NoError(t, c.Create(ctx, sa))
	if err := ReconcileAccessPolicy(ctx, c, u, true); err == nil {
		t.Fatal("recreated caller account was accepted")
	}
	assertAccessTransport(t, c, b, true)
	if err := SyncAccessTransports(ctx, c); err == nil {
		t.Fatal("transport worker accepted a replacement caller account")
	}
	assertAccessTransport(t, c, b, false)
	mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
	mustObject(t, c, schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"}, b.policy.Namespace, plan.ServerName)
}

func TestInternalGatewayGrantsSourceLastAndUsesSeparateIdentities(t *testing.T) {
	c, u := bindingFixture(t, RouteModeViaAppGateway)
	ctx := context.Background()
	b, err := readBinding(u)
	require.NoError(t, err)
	require.NoError(t, b.resolve(ctx, c))
	out, in := revoked(b.policy), revoked(b.gatewayPolicy())
	outPlan, _ := CompilePolicy(out, true)
	inPlan, _ := CompilePolicy(in, true)
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	if err := ReconcileAccessPolicy(ctx, c, u, true); err == nil {
		t.Fatal("unobserved gateway route was considered ready")
	}
	mustAbsent(t, c, inPlan.AuthorizationPolicyName, in.Namespace)
	mustAbsent(t, c, outPlan.AuthorizationPolicyName, out.Namespace)
	if err := SyncAccessTransports(ctx, c); err == nil {
		t.Fatal("unaccepted routes were considered ready for transport")
	}
	assertAccessTransport(t, c, b, false)
	route := b.gatewayRoute()
	rules, _, err := unstructured.NestedSlice(route.Object.Object, "spec", "rules")
	if err != nil || len(rules) != 1 {
		t.Fatalf("invalid gateway rules: %v", err)
	}
	filters, _, _ := unstructured.NestedSlice(rules[0].(map[string]any), "filters")
	removed, _, _ := unstructured.NestedStringSlice(filters[0].(map[string]any), "requestHeaderModifier", "remove")
	for _, name := range []string{"x-bfl-user", "x-caller-user", "x-caller-appid", "x-olares-caller-jwt", "x-caller-jwt", "remote-user", "remote-groups", "remote-name", "remote-email", "remote-access-token", "authelia-nonce"} {
		if !slices.Contains(removed, name) {
			t.Errorf("workload-only route forwards %s", name)
		}
	}
	observeRoute(t, c, route.Namespace, route.Name, policyRouteGroup, "Gateway", internalNamespace, internalGateway, internalListener)
	observeRoute(t, c, out.Namespace, outPlan.HTTPRouteName, "policy.linkerd.io", "Server", out.Namespace, outPlan.ServerName, "")
	observeRoute(t, c, in.Namespace, inPlan.HTTPRouteName, "policy.linkerd.io", "Server", in.Namespace, internalGateway+"-server", "")
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	for _, tc := range []struct{ ns, name, identityNS, account string }{
		{in.Namespace, inPlan.MeshTLSAuthName, "source-ns", "caller"},
		{out.Namespace, outPlan.MeshTLSAuthName, internalNamespace, internalAccount},
	} {
		obj := mustObject(t, c, schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "MeshTLSAuthentication"}, tc.ns, tc.name)
		got, _, _ := unstructured.NestedSlice(obj.Object, "spec", "identityRefs")
		want := []any{map[string]any{"kind": "ServiceAccount", "namespace": tc.identityNS, "name": tc.account}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("bound mesh identity was not enforced: %v", got)
		}
	}
	mustObject(t, c, authzGVK(), in.Namespace, inPlan.AuthorizationPolicyName)
	require.NoError(t, SyncAccessTransports(ctx, c))
	assertAccessTransport(t, c, b, true)
	require.NoError(t, unstructured.SetNestedField(u.Object, DesiredRevoked, "spec", "desiredState"))
	require.NoError(t, c.Update(ctx, u))
	require.ErrorContains(t, ReconcileAccessPolicy(ctx, c, u, true), "still has NetworkPolicyList")
	require.False(t, withdrawalConfirmed(u))
	mustAbsent(t, c, inPlan.AuthorizationPolicyName, in.Namespace)
	mustAbsent(t, c, outPlan.AuthorizationPolicyName, out.Namespace)
	require.NoError(t, SyncAccessTransports(ctx, c))
	assertAccessTransport(t, c, b, false)
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	require.True(t, withdrawalConfirmed(u))
}

func TestDeletionWaitsForStandaloneTransportWithdrawal(t *testing.T) {
	c, u := bindingFixture(t, RouteModeDirect)
	ctx := t.Context()
	b, err := readBinding(u)
	require.NoError(t, err)
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	p := b.transportPolicy(b.policy.SourceSANamespace, "target-egress")
	require.NoError(t, c.Create(ctx, &p))
	require.NoError(t, c.Delete(ctx, u))
	key := client.ObjectKeyFromObject(u)
	require.NoError(t, c.Get(ctx, key, u))
	if err := ReconcileAccessPolicy(ctx, c, u, true); err == nil {
		t.Fatal("grant finalizer released before transport withdrawal")
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(&p), &p); err != nil {
		t.Fatalf("application publisher removed transport: %v", err)
	}
	require.NoError(t, SyncAccessTransports(ctx, c))
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	if err := c.Get(ctx, key, u); !apierrors.IsNotFound(err) {
		t.Fatalf("grant remained after transport withdrawal: %v", err)
	}
}

func assertAccessTransport(t *testing.T, c client.Client, b boundPolicy, present bool) {
	t.Helper()
	for _, leg := range b.transportLegs() {
		out := b.transportPolicy(leg.from.namespace, leg.name+"-egress")
		var got netv1.NetworkPolicy
		if err := c.Get(context.Background(), client.ObjectKeyFromObject(&out), &got); !apierrors.IsNotFound(err) {
			t.Fatalf("unexpected egress policy %s: %v", out.Name, err)
		}
		in := b.transportPolicy(leg.to.namespace, leg.name+"-ingress")
		err := c.Get(context.Background(), client.ObjectKeyFromObject(&in), &got)
		if !present {
			if !apierrors.IsNotFound(err) {
				t.Fatalf("unexpected retained ingress policy %s: %v", in.Name, err)
			}
			continue
		}
		if err != nil || !security.IsAppServiceManagedExternalNP(&got) {
			t.Fatalf("missing or unrecognizable ingress policy %s: %v", in.Name, err)
		}
		if len(got.Spec.PolicyTypes) != 1 || got.Spec.PolicyTypes[0] != netv1.PolicyTypeIngress || len(got.Spec.Egress) != 0 || len(got.Spec.Ingress) != 1 {
			t.Fatalf("unexpected policy directions for %s: %+v", in.Name, got.Spec)
		}
		peers := got.Spec.Ingress[0].From
		if len(peers) != 1 || peers[0].PodSelector == nil || peers[0].NamespaceSelector == nil ||
			peers[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != leg.from.namespace ||
			!maps.Equal(peers[0].PodSelector.MatchLabels, accessTransportSelector(leg.from.selector).MatchLabels) ||
			!maps.Equal(got.Spec.PodSelector.MatchLabels, accessTransportSelector(leg.to.selector).MatchLabels) {
			t.Fatalf("transport policy %s is not restricted to the bound workloads: %+v", in.Name, got.Spec)
		}
	}
}

func bindingFixture(t *testing.T, mode string, configure ...func(*fake.ClientBuilder)) (client.Client, *unstructured.Unstructured) {
	t.Helper()
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = netv1.AddToScheme(s)
	_ = discoveryv1.AddToScheme(s)
	makeObj := func(gvk schema.GroupVersionKind, ns, name, uid string, spec map[string]any) *unstructured.Unstructured {
		u := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
		u.SetGroupVersionKind(gvk)
		u.SetNamespace(ns)
		u.SetName(name)
		u.SetUID(types.UID(uid))
		u.SetGeneration(1)
		return u
	}
	ref := func(name string) map[string]any { return map[string]any{"name": name, "uid": name + "-uid"} }
	release := map[string]any{"applicationId": "source-id", "publisherId": "publisher", "version": "1.0.0", "artifactDigest": "sha256:source"}
	targetRelease := map[string]any{"applicationId": "target-id", "publisherId": "publisher", "version": "1.0.0", "artifactDigest": "sha256:target"}
	profile := map[string]any{"ownership": "User", "workloadClass": "Application", "ownerUserId": "alice"}
	scope := map[string]any{"sourceProfile": profile, "targetProfile": profile, "relation": "SameUser", "userContext": "WorkloadOnly", "delivery": mode}
	if mode == RouteModeViaAppGateway {
		scope["gatewayRef"] = map[string]any{"name": internalGateway, "uid": "internal-uid", "listenerName": internalListener}
	}
	target := map[string]any{
		"instanceRef": ref("target"), "namespaceRef": ref("target-ns"), "capabilitySetRef": ref("catalog"), "capabilityId": "read",
		"workload": map[string]any{"name": "target", "uid": "target-dep", "kind": "Deployment"}, "serviceAccount": ref("provider"),
		"service": map[string]any{"name": "backend", "uid": "backend-uid", "servicePort": int64(80), "containerPort": int64(8080)},
	}
	source := map[string]any{
		"instanceRef": ref("source"), "namespaceRef": ref("source-ns"), "workload": map[string]any{"name": "source", "uid": "source-dep", "kind": "Deployment"},
		"serviceAccount": ref("caller"), "release": release, "requestDigest": "sha256:intent",
	}
	approval := "2026-11-01T10:00:00Z"
	req := makeObj(accessGVK("AppAccessRequest"), PolicyNamespace, "request", "request-uid", map[string]any{
		"requesterUserId": "alice", "requestDigest": "sha256:intent", "sourceRelease": release, "accessScope": scope,
		"target": target, "expiresAt": "2026-11-01T11:00:00Z",
	})
	req.Object["status"] = map[string]any{"decision": map[string]any{"outcome": "Approved", "receiptId": "receipt", "actorUserId": "alice", "decidedAt": approval, "intentDigest": "sha256:approved", "intentDigestVersion": "v4"}}
	catalog := makeObj(accessGVK("AppCapabilitySet"), PolicyNamespace, "catalog", "catalog-uid", map[string]any{
		"release": targetRelease, "reviewRef": "review", "capabilities": []any{map[string]any{"id": "read", "protocol": "HTTP", "portName": "http", "serviceKey": "backend",
			"rules": []any{map[string]any{"method": "GET", "path": "/read", "pathType": "Exact"}}}},
	})
	policy := makeObj(accessGVK("AppAccessPolicy"), PolicyNamespace, "request-request-uid", "binding-uid", map[string]any{
		"desiredState": "Active", "binding": map[string]any{"accessScope": scope, "source": source, "target": target, "requestRef": ref("request"),
			"consent": map[string]any{"receiptId": "receipt", "userId": "alice", "confirmedAt": approval, "intentDigest": "sha256:approved", "intentDigestVersion": "v4"}},
	})
	objs := []client.Object{req, catalog, policy}
	for _, v := range []struct {
		name, ns, sa string
		release      map[string]any
	}{
		{"source", "source-ns", "caller", release}, {"target", "target-ns", "provider", targetRelease},
	} {
		app := makeObj(schema.GroupVersionKind{Group: "app.bytetrade.io", Version: "v1alpha1", Kind: "Application"}, "", v.name, v.name+"-uid",
			map[string]any{"namespace": v.ns, "appid": v.release["applicationId"], "owner": "alice"})
		app.SetAnnotations(map[string]string{"access.olares.io/release-version": "1.0.0", "access.olares.io/publisher-id": "publisher", "access.olares.io/artifact-digest": v.release["artifactDigest"].(string)})
		dep := makeObj(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, v.ns, v.name, v.name+"-dep", map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": v.name}},
			"template": map[string]any{"spec": map[string]any{"serviceAccountName": v.sa, "containers": []any{
				map[string]any{"name": "web", "ports": []any{map[string]any{"name": "http", "containerPort": int64(8080)}}},
			}}},
		})
		objs = append(objs, app, dep, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: v.ns, UID: types.UID(v.ns + "-uid")}},
			&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: v.sa, Namespace: v.ns, UID: types.UID(v.sa + "-uid")}})
	}
	objs = append(objs, meshServiceFixture("target-ns", "backend", "provider", 80, 8080, map[string]string{"app": "target"})...)
	if mode == RouteModeViaAppGateway {
		objs = append(objs, meshServiceFixture(internalNamespace, internalGateway, internalAccount, 8080, internalPort, internalSelector())...)
		gw := makeObj(gatewayGVK, internalNamespace, internalGateway, "internal-uid", map[string]any{
			"infrastructure": map[string]any{"parametersRef": map[string]any{"name": internalGateway}},
			"listeners": []any{map[string]any{
				"name": internalListener, "protocol": "HTTP", "hostname": "*.access.olares.internal", "port": int64(8080),
				"allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "Selector",
					"selector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": PolicyNamespace}},
				}},
			}},
		})
		gw.Object["status"] = map[string]any{"conditions": observed(1, "Programmed"), "listeners": []any{
			map[string]any{"name": internalListener, "conditions": observed(1, "Programmed", "ResolvedRefs")},
		}}
		server := makeObj(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"}, internalNamespace, internalGateway+"-server", "server-uid", map[string]any{
			"port": int64(internalPort), "proxyProtocol": "HTTP/1", "accessPolicy": "deny", "podSelector": map[string]any{},
		})
		_ = unstructured.SetNestedStringMap(server.Object, internalSelector(), "spec", "podSelector", "matchLabels")
		objs = append(objs, gw, server)
	}
	policyType := &unstructured.Unstructured{}
	policyType.SetGroupVersionKind(accessGVK("AppAccessPolicy"))
	builder := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).WithStatusSubresource(policyType)
	for _, opt := range configure {
		opt(builder)
	}
	c := builder.Build()
	u := mustObject(t, c, accessGVK("AppAccessPolicy"), PolicyNamespace, "request-request-uid")
	return c, u
}

func meshServiceFixture(ns, name, sa string, sp, cp int32, selector map[string]string) []client.Object {
	uid := types.UID(name + "-uid")
	podUID := types.UID(name + "-pod")
	labels := map[string]string{"linkerd.io/control-plane-ns": "os-mesh"}
	for k, v := range selector {
		labels[k] = v
	}
	return []client.Object{
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, UID: uid},
			Spec: corev1.ServiceSpec{Selector: selector, Ports: []corev1.ServicePort{{Name: "http", Port: sp, TargetPort: intstr.FromInt32(cp)}}}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, UID: podUID, Labels: labels}, Spec: corev1.PodSpec{ServiceAccountName: sa, InitContainers: []corev1.Container{{Name: "linkerd-init"}}, Containers: []corev1.Container{{Name: "linkerd-proxy"}}},
			Status: corev1.PodStatus{PodIP: "10.0.0.42", ContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}}},
		&discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name,
			Labels:          map[string]string{discoveryv1.LabelServiceName: name},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Service", Name: name, UID: uid, Controller: ptr.To(true)}}},
			Ports: []discoveryv1.EndpointPort{{Name: ptr.To("http"), Port: &cp}}, Endpoints: []discoveryv1.Endpoint{{
				Addresses: []string{"10.0.0.42"}, Conditions: discoveryv1.EndpointConditions{Ready: ptr.To(true)}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: ns, Name: name, UID: podUID},
			}}},
	}
}

func TestAppAccessEndpointMustMatchApprovedMeshWorkload(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*corev1.Pod, *discoveryv1.EndpointSlice)
	}{
		{"missing interception", func(p *corev1.Pod, _ *discoveryv1.EndpointSlice) { p.Spec.InitContainers = nil }},
		{"foreign workload", func(p *corev1.Pod, _ *discoveryv1.EndpointSlice) { delete(p.Labels, "app") }},
		{"wrong account", func(p *corev1.Pod, _ *discoveryv1.EndpointSlice) { p.Spec.ServiceAccountName = "other" }},
		{"foreign address", func(_ *corev1.Pod, s *discoveryv1.EndpointSlice) { s.Endpoints[0].Addresses = []string{"10.0.0.43"} }},
		{"stale service", func(_ *corev1.Pod, s *discoveryv1.EndpointSlice) { s.OwnerReferences[0].UID = "old" }},
		{"cross-tenant target", func(_ *corev1.Pod, s *discoveryv1.EndpointSlice) { s.Endpoints[0].TargetRef.Namespace = "other-tenant" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := meshServiceFixture("tenant", "backend", "receiver", 80, 8080, map[string]string{"app": "backend"})
			tc.change(objects[1].(*corev1.Pod), objects[2].(*discoveryv1.EndpointSlice))
			c := fake.NewClientBuilder().WithObjects(objects...).Build()
			if err := checkMeshService(t.Context(), c, "tenant", "backend", "receiver", 80, 8080); err == nil {
				t.Fatal("unbound endpoint accepted")
			}
		})
	}
}

func observed(gen int64, conditions ...string) []any {
	var out []any
	for _, kind := range conditions {
		out = append(out, map[string]any{"type": kind, "status": "True", "observedGeneration": gen})
	}
	return out
}

func observeRoute(t *testing.T, c client.Client, ns, name, group, kind, parentNS, parent, section string) {
	t.Helper()
	u := mustObject(t, c, routeGVK, ns, name)
	controller := "linkerd.io/policy-controller"
	if kind == "Gateway" {
		controller = "gateway.envoyproxy.io/gatewayclass-controller"
	}
	u.Object["status"] = map[string]any{"parents": []any{map[string]any{
		"controllerName": controller,
		"parentRef":      map[string]any{"group": group, "kind": kind, "namespace": parentNS, "name": parent, "sectionName": section},
		"conditions":     observed(u.GetGeneration(), "Accepted", "ResolvedRefs"),
	}}}
	require.NoError(t, c.Update(context.Background(), u))
}
func authzGVK() schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "AuthorizationPolicy"}
}
func mustAbsent(t *testing.T, c client.Client, name, ns string) {
	t.Helper()
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(authzGVK())
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: name}, u); !apierrors.IsNotFound(err) {
		t.Fatalf("authorization %s/%s was not absent: %v", ns, name, err)
	}
}
func mustObject(t *testing.T, c client.Client, gvk schema.GroupVersionKind, ns, name string) *unstructured.Unstructured {
	t.Helper()
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: name}, u))
	return u
}

func TestBindingRequiresApprovalForSameScopeAndCatalogService(t *testing.T) {
	for _, tc := range []struct {
		name, resource, field, replacement string
	}{
		{"receipt drift", "request", "receiptId", "other-receipt"},
		{"different method scope", "request", "intentDigest", "sha256:other"},
		{"unapproved gateway", "request", "outcome", "Denied"},
		{"different catalog service", "catalog", "serviceKey", "other-service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c, u := bindingFixture(t, RouteModeDirect)
			b, err := readBinding(u)
			require.NoError(t, err)
			if tc.resource == "request" {
				req := mustObject(t, c, accessGVK("AppAccessRequest"), PolicyNamespace, tc.resource)
				require.NoError(t, unstructured.SetNestedField(req.Object, tc.replacement, "status", "decision", tc.field))
				require.NoError(t, c.Update(ctx, req))
			} else {
				catalog := mustObject(t, c, accessGVK("AppCapabilitySet"), PolicyNamespace, tc.resource)
				items, _, _ := unstructured.NestedSlice(catalog.Object, "spec", "capabilities")
				items[0].(map[string]any)[tc.field] = tc.replacement
				require.NoError(t, unstructured.SetNestedSlice(catalog.Object, items, "spec", "capabilities"))
				require.NoError(t, c.Update(ctx, catalog))
			}
			if err := ReconcileAccessPolicy(ctx, c, u, true); err == nil {
				t.Fatal("a grant with drifted approval or capability admitted")
			}
			plan, _ := CompilePolicy(revoked(b.policy), true)
			mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
		})
	}
}

func TestGrantCannotBeRenamedToReuseItsApproval(t *testing.T) {
	_, u := bindingFixture(t, RouteModeDirect)
	u.SetName("second-grant-for-the-same-request")
	if _, err := readBinding(u); err == nil {
		t.Fatal("a renamed grant could replay a revoked approval")
	}
}

func TestSameTenantGrantWithdrawnOnOwnershipChange(t *testing.T) {
	for _, side := range []string{"source", "target"} {
		for _, change := range []string{"other-owner", "system", "shared", "legacy-shared", "cluster-scoped"} {
			t.Run(side+"/"+change, func(t *testing.T) {
				ctx := context.Background()
				c, policy := bindingFixture(t, RouteModeDirect)
				b, err := readBinding(policy)
				require.NoError(t, err)
				require.NoError(t, ReconcileAccessPolicy(ctx, c, policy, true))
				require.NoError(t, b.resolve(ctx, c))
				plan, err := CompilePolicy(revoked(b.policy), true)
				require.NoError(t, err)
				if err := ReconcileAccessPolicy(ctx, c, policy, true); err == nil {
					t.Fatal("unobserved route was considered ready")
				}
				observeRoute(t, c, b.policy.Namespace, plan.HTTPRouteName, "policy.linkerd.io", "Server", b.policy.Namespace, plan.ServerName, "")
				require.NoError(t, ReconcileAccessPolicy(ctx, c, policy, true))
				mustObject(t, c, authzGVK(), b.policy.Namespace, plan.AuthorizationPolicyName)
				app := mustObject(t, c, schema.GroupVersionKind{Group: "app.bytetrade.io", Version: "v1alpha1", Kind: "Application"}, "", side)
				spec := app.Object["spec"].(map[string]any)
				switch change {
				case "other-owner":
					spec["owner"] = "bob"
				case "system":
					spec["isSysApp"] = true
				case "shared":
					app.SetLabels(map[string]string{"app.bytetrade.io/app-shared": "true"})
				case "legacy-shared":
					app.SetLabels(map[string]string{"app.bytetrade.io/scope": "shared"})
				case "cluster-scoped":
					spec["settings"] = map[string]any{"clusterScoped": "true"}
				}
				require.NoError(t, c.Update(ctx, app))
				if err := ReconcileAccessPolicy(ctx, c, policy, true); err == nil {
					t.Fatal("expected ownership change to invalidate the grant")
				}
				mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
			})
		}
	}
}

func TestBoundApplicationOwnership(t *testing.T) {
	ctx := context.Background()
	c, policy := bindingFixture(t, RouteModeDirect)
	side := objectMap(policy.Object, "spec", "binding", "source")
	release := objectMap(side, "release")
	app := mustObject(t, c, schema.GroupVersionKind{Group: "app.bytetrade.io", Version: "v1alpha1", Kind: "Application"}, "", "source")
	for _, tc := range []struct {
		profile, namespace string
		system             any
		shared             string
		want               bool
	}{
		{"Platform", "os-framework", true, "", true},
		{"Platform", "user-space-alice", true, "", false},
		{"Shared", "user-space-alice", false, "true", false},
		{"Platform", "os-framework", false, "", false},
		{"Shared", "editor-shared", false, "true", true},
		{"Shared", "editor-shared", false, "", false},
		{"Shared", "editor-shared", true, "true", false},
		{"User", "editor-alice", "invalid", "", false},
		{"Unknown", "editor-alice", false, "", false},
	} {
		side["namespaceRef"].(map[string]any)["name"] = tc.namespace
		app.Object["spec"].(map[string]any)["namespace"] = tc.namespace
		app.Object["spec"].(map[string]any)["isSysApp"] = tc.system
		app.SetLabels(map[string]string{"app.bytetrade.io/app-shared": tc.shared})
		require.NoError(t, c.Update(ctx, app))
		_, err := boundApplication(ctx, c, side, release, map[string]any{"ownership": tc.profile})
		if (err == nil) != tc.want {
			t.Errorf("profile %s, system %v, shared %q: %v", tc.profile, tc.system, tc.shared, err)
		}
	}
}

func TestAdmissionOutageWithdrawsExistingAllowAndPreservesRevocation(t *testing.T) {
	ctx := context.Background()
	c, u := bindingFixture(t, RouteModeDirect)
	b, err := readBinding(u)
	require.NoError(t, err)
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	require.NoError(t, b.resolve(ctx, c))
	plan, err := CompilePolicy(revoked(b.policy), true)
	require.NoError(t, err)
	if err := ReconcileAccessPolicy(ctx, c, u, true); err == nil {
		t.Fatal("unobserved Linkerd route approved")
	}
	observeRoute(t, c, b.policy.Namespace, plan.HTTPRouteName, "policy.linkerd.io", "Server", b.policy.Namespace, plan.ServerName, "")
	require.NoError(t, ReconcileAccessPolicy(ctx, c, u, true))
	mustObject(t, c, authzGVK(), b.policy.Namespace, plan.AuthorizationPolicyName)

	require.NoError(t, reconcilePolicyPass(ctx, c, false))
	mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
	grant := mustObject(t, c, accessGVK("AppAccessPolicy"), PolicyNamespace, u.GetName())
	if value(grant.Object, "spec", "desiredState") != DesiredActive {
		t.Fatal("an admission outage changed the approved desired state")
	}
	require.NoError(t, unstructured.SetNestedField(grant.Object, DesiredRevoked, "spec", "desiredState"))
	require.NoError(t, c.Update(ctx, grant))
	require.NoError(t, reconcilePolicyPass(ctx, c, true))
	mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
	mustObject(t, c, schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"}, b.policy.Namespace, plan.ServerName)
}

func TestReviewedPortResolution(t *testing.T) {
	for _, tc := range []struct {
		name     string
		target   any
		protocol string
		ports    []int64
		want     int64
	}{
		{"default service port", nil, "TCP", []int64{80}, 80},
		{"named target", "web", "TCP", []int64{8080}, 8080},
		{"numeric target", int64(8080), "", []int64{8080}, 8080},
		{"missing declared port", int64(8080), "TCP", []int64{9000}, 0},
		{"ambiguous named port", "web", "TCP", []int64{8080, 9000}, 0},
		{"UDP service", "web", "UDP", []int64{8080}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := map[string]any{"spec": map[string]any{"ports": []any{map[string]any{"name": "http", "port": int64(80), "protocol": tc.protocol, "targetPort": tc.target}}}}
			var containers []any
			for _, p := range tc.ports {
				containers = append(containers, map[string]any{"ports": []any{map[string]any{"name": "web", "containerPort": p}}})
			}
			workload := map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": containers}}}}
			sp, cp, err := resolveHTTPPort(service, workload, "http")
			if tc.want == 0 {
				if err == nil {
					t.Fatal("invalid binding accepted")
				}
				return
			}
			if err != nil || sp != 80 || cp != tc.want {
				t.Fatalf("resolved Service port %d and container port %d: %v", sp, cp, err)
			}
		})
	}
}
