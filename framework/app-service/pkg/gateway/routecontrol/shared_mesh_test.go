package routecontrol

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/cluster"
	gateway "github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	application "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestManagedSharedEndpoints(t *testing.T) {
	t.Setenv("TRAFFIC_ENTRY_UID", "control")
	ctx := t.Context()
	ns := meshSharedNamespace()
	ns.Annotations = map[string]string{"linkerd.io/inject": "disabled", "config.linkerd.io/default-inbound-policy": "all-unauthenticated"}
	c := fake.NewClientBuilder().WithObjects(ns).Build()
	require.NoError(t, ensureSharedNamespaceLinkerdInject(ctx, c, ns.Name, false))
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(ns), ns))
	require.Equal(t, "enabled", ns.Annotations["linkerd.io/inject"])
	require.Equal(t, "all-authenticated", ns.Annotations["config.linkerd.io/default-inbound-policy"])
	svc := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "forum", Namespace: ns.Name, UID: "service"}, Spec: core.ServiceSpec{Selector: map[string]string{"app": "forum"}}}
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "forum-0", Namespace: ns.Name, UID: "pod", Labels: map[string]string{"app": "forum", "linkerd.io/control-plane-ns": "os-mesh"}, Annotations: map[string]string{"linkerd.io/proxy-version": "test"}},
		Spec:   core.PodSpec{Containers: []core.Container{{Name: "linkerd-proxy", Ports: []core.ContainerPort{{ContainerPort: 4143, Protocol: core.ProtocolTCP}}}}},
		Status: core.PodStatus{PodIP: "10.0.0.1", Conditions: []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}, ContainerStatuses: []core.ContainerStatus{{Name: "linkerd-proxy", Ready: true, ContainerID: "runtime", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}}
	ep := &discovery.EndpointSlice{ObjectMeta: meta.ObjectMeta{Name: "forum-1", Namespace: ns.Name, Labels: map[string]string{discovery.LabelServiceName: "forum"}, OwnerReferences: []meta.OwnerReference{{UID: svc.UID, Controller: ptr.To(true)}}}, Endpoints: []discovery.Endpoint{{Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}, Addresses: []string{"10.0.0.1"}, TargetRef: &core.ObjectReference{Kind: "Pod", Name: p.Name, Namespace: p.Namespace, UID: p.UID}}}}
	check := func(want bool, objs ...client.Object) {
		t.Helper()
		ready, err := meshedEndpoints(ctx, fake.NewClientBuilder().WithObjects(objs...).Build(), svc)
		require.NoError(t, err)
		require.Equal(t, want, ready)
	}
	check(true, p, ep)
	t.Run("JWT acceptance gates attachment", func(t *testing.T) { exerciseSharedRoute(t, ns, svc, p, ep) })
	check(false, p)
	other := p.DeepCopy()
	other.Name = "stale"
	other.UID = "old"
	other.Labels = map[string]string{"app": "forum"}
	check(false, p, other, ep)
	native := p.DeepCopy()
	native.Spec.InitContainers, native.Spec.Containers = native.Spec.Containers, nil
	native.Status.InitContainerStatuses, native.Status.ContainerStatuses = native.Status.ContainerStatuses, nil
	check(true, native, ep)
	for _, change := range []func(*core.Pod){
		func(p *core.Pod) { p.Spec.HostNetwork = true },
		func(p *core.Pod) { p.Spec.Containers = nil },
		func(p *core.Pod) { p.Status.ContainerStatuses[0].Ready = false },
		func(p *core.Pod) { p.Annotations["config.linkerd.io/skip-inbound-ports"] = "80" },
		func(p *core.Pod) { p.Annotations["config.linkerd.io/opaque-ports"] = "80" },
	} {
		bad := p.DeepCopy()
		change(bad)
		check(false, bad, ep)
	}
	for _, change := range []func(*discovery.EndpointSlice){
		func(s *discovery.EndpointSlice) { s.OwnerReferences = nil },
		func(s *discovery.EndpointSlice) { s.Endpoints[0].Addresses[0] = "10.0.0.2" },
		func(s *discovery.EndpointSlice) { s.Endpoints[0].TargetRef.UID = "foreign" },
		func(s *discovery.EndpointSlice) { s.Endpoints[0].Conditions.Ready = ptr.To(false) },
	} {
		bad := ep.DeepCopy()
		change(bad)
		check(false, p, bad)
	}
}

func exerciseSharedRoute(t *testing.T, ns *core.Namespace, svc *core.Service, p *core.Pod, ep *discovery.EndpointSlice) {
	ctx := t.Context()
	cluster.PrimePlatformDomainForTest("example.org")
	t.Cleanup(cluster.ResetPlatformDomainForTest)
	scheme := testScheme(t)
	require.NoError(t, application.AddToScheme(scheme))
	require.NoError(t, discovery.AddToScheme(scheme))
	control := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: access.Namespace, UID: "control"}}
	ns.UID = "ns"
	ns.Status.Phase = core.NamespaceActive
	svc.Spec.Type = core.ServiceTypeClusterIP
	svc.Spec.Ports = []core.ServicePort{{Name: "http", Protocol: core.ProtocolTCP, Port: 8080}}
	app := &application.Application{ObjectMeta: meta.ObjectMeta{Name: "forum", UID: "application", Labels: map[string]string{"app.bytetrade.io/app-shared": "true"}, Annotations: map[string]string{gateway.AnnotationRouteMode: gateway.AnnotationRouteModeGateway}}}
	app.Spec.Name, app.Spec.Appid, app.Spec.Namespace = "forum", "abc123", ns.Name
	e := application.Entrance{Name: "web", Host: svc.Name, Port: 8080}
	app.Spec.SharedEntrances = []application.Entrance{e}
	spec, err := gateway.BuildSpecForEntrance(app, e, 0, 1, svc, "example.org", srr.EntranceClassShared)
	require.NoError(t, err)
	r := &srr.SharedRouteRegistry{ObjectMeta: meta.ObjectMeta{Name: "shared-abc123-web", Namespace: ns.Name, UID: "route", Generation: 1, Labels: map[string]string{ManagedByLabel: ManagedByValue}, OwnerReferences: []meta.OwnerReference{{APIVersion: application.GroupVersion.String(), Kind: "Application", Name: app.Name, UID: app.UID, Controller: ptr.To(true)}}}, Spec: spec}
	objs := []client.Object{control, ns, app, svc, p, ep, r}
	proof, ok := network.RouteEvidence(r, svc)
	require.True(t, ok)
	refs := map[string]string{string(r.UID): proof}
	catalog, err := network.Load()
	require.NoError(t, err)
	policies, err := catalog.Compile(network.Inputs{Namespace: ns, Routes: refs, ProxyRoutes: refs})
	require.NoError(t, err)
	for i := range policies {
		policy := &policies[i]
		policy.UID = types.UID(policy.Name)
		policy.Annotations[network.InstallationKey] = "control"
		if policy.Name != "mesh-inbound" {
			require.Empty(t, policy.Spec.Ingress)
		}
		objs = append(objs, policy)
	}
	clientAPI := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	require.True(t, sharedRegistration(ctx, clientAPI, r))
	check := func(want meta.ConditionStatus) {
		t.Helper()
		got, err := reconcileMeshedShared(ctx, clientAPI, r, control.UID)
		require.NoError(t, err)
		require.Equal(t, want, got.Status, got.Message)
	}
	check(meta.ConditionFalse)
	route := new(unstructured.Unstructured)
	route.SetGroupVersionKind(gatewayGVK.GroupVersion().WithKind("HTTPRoute"))
	key := client.ObjectKeyFromObject(r)
	read := func(attach bool) {
		t.Helper()
		require.NoError(t, clientAPI.Get(ctx, key, route))
		rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
		_, found := rules[0].(map[string]any)["backendRefs"]
		require.Equal(t, attach, found)
		require.True(t, (access.EntryRoutes{r.Name: r.UID}).Owns(route))
	}
	read(false)
	policy := desiredSharedRouteSecurityPolicy(r)
	require.NoError(t, clientAPI.Get(ctx, client.ObjectKeyFromObject(policy), policy))
	require.True(t, (access.EntryRoutes{r.Name: r.UID}).Owns(policy))
	acknowledgeEntry(policy, sharedGatewaySectN)
	require.NoError(t, clientAPI.Update(ctx, policy))
	check(meta.ConditionFalse)
	read(true)
	acknowledgeEntry(route, sharedGatewaySectN)
	require.NoError(t, clientAPI.Update(ctx, route))
	check(meta.ConditionTrue)
	r.Spec.Upstream.ServiceName = "foreign"
	check(meta.ConditionFalse)
	require.Error(t, clientAPI.Get(ctx, key, route))
}
