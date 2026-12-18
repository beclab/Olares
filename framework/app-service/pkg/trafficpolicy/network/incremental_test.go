package network

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	route "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	reg "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestNamespaceEventBurst(t *testing.T) {
	q := &namespaceQueue{}
	var producers sync.WaitGroup
	for n := 0; n < 10; n++ {
		producers.Add(1)
		go func() {
			defer producers.Done()
			ns := fmt.Sprintf("tenant-%d", n)
			obj := &meta.PartialObjectMetadata{ObjectMeta: meta.ObjectMeta{Name: "test", Namespace: ns}}
			for j := 0; j < 10000; j++ {
				q.add("networkpolicies", obj)
			}
		}()
	}
	producers.Wait()
	batch := q.take()
	require.Len(t, batch.names, 10)
	require.False(t, batch.all)
	require.True(t, q.take().empty())
	obj := &meta.PartialObjectMetadata{ObjectMeta: meta.ObjectMeta{Name: "tenant", Namespace: "app"}}
	q.add("namespaces", obj)
	q.add("endpointslices", obj)
	q.add("services", obj)
	q.add("applications", obj)
	q.add("nodes", obj)
	change := q.take()
	require.True(t, change.dependencies && change.nodes)
	require.ElementsMatch(t, []string{"tenant", "os-gateway", "os-framework", "app"}, change.names.UnsortedList())
	q.requeue(batch)
	require.Len(t, q.take().names, 10)
	q.invalidate()
	q.add("networkpolicies", obj)
	require.True(t, q.take().all)
	for i := range 1100 {
		obj.Namespace = fmt.Sprintf("tenant-%d", i)
		q.add("services", obj)
	}
	require.True(t, q.take().all)
}

func TestInvalidateMovedRouteAndReplacedCaller(t *testing.T) {
	spaces := tenantScopes(3)
	old, newName, other := spaces[0].Name, spaces[1].Name, spaces[2].Name
	x := BuildIndex(nil, nil, nil, nil)
	x.routes[old] = map[string]string{"route": "evidence"}
	x.identities[other] = []appIdentity{{name: "reader", owner: "alice"}}
	var state networkState
	state.changed(&changeSet{all: true}, x, spaces)
	change := changeSet{}
	delete(x.routes, old)
	x.routes[newName] = map[string]string{"route": "new"}
	state.changed(&change, x, spaces)
	require.ElementsMatch(t, []string{old, newName}, change.names.UnsortedList())
	change = changeSet{}
	x.identities[other] = []appIdentity{{name: "reader", owner: "bob"}}
	state.changed(&change, x, spaces)
	require.ElementsMatch(t, []string{other, "os-gateway"}, change.names.UnsortedList())
	change = changeSet{}
	state.changed(&change, x, spaces)
	require.True(t, change.empty())
	x.identities[other] = []appIdentity{{name: "reader", owner: "alice"}}
	state.recordLocal(x, spaces[2:], &change)
	require.Equal(t, []string{"os-gateway"}, change.names.UnsortedList())
	x.identities[other] = []appIdentity{{name: "reader", owner: "bob"}}
	state.changed(&change, x, spaces)
	require.ElementsMatch(t, []string{other, "os-gateway"}, change.names.UnsortedList())
	change = changeSet{}
	state.invalidateNodes(&change, &core.NodeList{}, nil)
	require.True(t, change.all)
	change = changeSet{}
	state.invalidateNodes(&change, &core.NodeList{}, nil)
	require.True(t, change.empty(), "heartbeat must not rebuild policies")
	change = changeSet{}
	state.invalidateNodes(&change, &core.NodeList{}, []string{"10.0.0.1/32"})
	require.True(t, change.all, "tunnels are shared")
}

func tenantScopes(n int) []core.Namespace {
	spaces := make([]core.Namespace, n)
	for i := range spaces {
		owner := fmt.Sprintf("owner-%d", i)
		spaces[i] = core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-" + owner, UID: types.UID(owner), Labels: map[string]string{"bytetrade.io/ns-owner": owner}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	}
	return spaces
}

func TestScopedInventoryAndReceipt(t *testing.T) {
	k := fake.NewClientset()
	e := executor{kube: k, Identity: Identity{Installation: "install", Revision: "rev", JWKS: 8444}}
	var err error
	e.catalog, err = Load()
	require.NoError(t, err)
	spaces := tenantScopes(64)
	first := spaces[0].Name
	var batch changeSet
	batch.enqueue(first)
	partial := true
	k.PrependReactor("list", "networkpolicies", func(a kt.Action) (bool, runtime.Object, error) {
		require.Equal(t, first, a.GetNamespace())
		list := &net.NetworkPolicyList{ListMeta: meta.ListMeta{ResourceVersion: "1"}}
		if partial {
			list.Continue = "next"
		}
		return true, list, nil
	})
	_, err = e.readPolicies(t.Context(), batch, spaces)
	require.ErrorContains(t, err, "partial policy inventory")
	partial = false
	grouped, err := e.readPolicies(t.Context(), batch, spaces)
	require.NoError(t, err)
	require.Len(t, grouped, 1)
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: Receipt, Namespace: ControlNamespace}, Data: map[string]string{}}
	_, inventory, err := e.components(cm, nil, nil, changeSet{all: true})
	require.NoError(t, err)
	cm.Data = map[string]string{inventoryKey: inventory, inventoryHash: digest(inventory), "installation": "install", "revision": "rev", "templates": e.catalog.Digest}
	for i := range spaces {
		cm.Data["ns."+spaces[i].Name] = string(spaces[i].UID)
		cm.Data["policies."+spaces[i].Name] = "untouched"
	}
	require.NoError(t, k.Tracker().Add(cm))
	require.NoError(t, k.Tracker().Add(&spaces[0]))
	x := BuildIndex(nil, nil, nil, nil)
	run := func(ctx context.Context, current *core.ConfigMap) syncResult {
		res, err := e.applyBatch(ctx, batch, current, networkSnapshot{spaces: spaces, grouped: grouped, index: x, state: networkState{completed: true}})
		require.NoError(t, err)
		return res
	}
	res := run(t.Context(), cm.DeepCopy())
	require.True(t, res.pending.includes(first))
	got, err := k.CoreV1().ConfigMaps(ControlNamespace).Get(t.Context(), Receipt, meta.GetOptions{})
	require.NoError(t, err)
	want := maps.Clone(cm.Data)
	want["ns."+first] = "pending"
	delete(want, "policies."+first)
	require.Equal(t, want, got.Data)
	plan, err := e.catalog.Plan(Inputs{Namespace: &spaces[0], JWKS: 8444}, e.Installation)
	require.NoError(t, err)
	for _, p := range plan.policies {
		p.UID = types.UID(p.Name)
		p.ResourceVersion = "42"
		grouped[first].Items = append(grouped[first].Items, *p)
	}
	require.True(t, run(t.Context(), got).pending.empty())
	got, err = k.CoreV1().ConfigMaps(ControlNamespace).Get(t.Context(), Receipt, meta.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, string(spaces[0].UID), got.Data["ns."+first])
	k.ClearActions()
	run(t.Context(), got)
	require.Empty(t, k.Actions(), "stable scope must not update the shared receipt")
}

func TestScopedApplicationDependencies(t *testing.T) {
	spaces := []core.Namespace{{ObjectMeta: meta.ObjectMeta{Name: "desk-alice", Labels: map[string]string{"bytetrade.io/ns-owner": "alice"}}}}
	a := app.Application{ObjectMeta: meta.ObjectMeta{Name: "desk-alice-desk", UID: "app"}}
	a.Spec.Namespace, a.Spec.Name, a.Spec.Owner = "desk-alice", "desk", "alice"
	a.Spec.Settings = map[string]string{"clusterAppRef": "storage,search"}
	var state networkState
	check := func(changed, blocked bool) {
		t.Helper()
		x := BuildIndex([]app.Application{a}, nil, nil, nil)
		batch := changeSet{}
		state.changed(&batch, x, spaces)
		require.Equal(t, changed, batch.includes("desk-alice"))
		require.False(t, batch.includes("os-gateway"))
		require.Equal(t, blocked, state.dependencies["desk-alice"].invalid)
	}
	check(true, false)
	require.Equal(t, []string{"search", "storage"}, state.dependencies["desk-alice"].references)
	a.Spec.Settings["clusterAppRef"] = "search,storage"
	check(false, false)
	a.Spec.Settings["clusterAppRef"] = "search"
	check(true, false)
	a.Spec.Owner = "mallory"
	check(true, true)
	a.DeletionTimestamp = &meta.Time{}
	check(true, false)
	require.Empty(t, state.dependencies["desk-alice"].references)
}

func TestGatewayNodeChangeRequiresLiveEnrollment(t *testing.T) {
	control := core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ControlNamespace, UID: "install", Annotations: map[string]string{
		access.NamespacesKey: "{\"os-gateway\":\"gw/true\"}", access.Group + "/entry-hosts": "10.0.0.1,10.0.0.2",
	}}}
	gateway := core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-gateway", UID: "gw"}}
	spaces := []core.Namespace{control, gateway}
	k := fake.NewClientset(&control, &gateway)
	for _, role := range access.WriterRoles() {
		require.NoError(t, k.Tracker().Add(&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: role.Name, Namespace: ControlNamespace, UID: types.UID(role.Name)}}))
	}
	e := executor{kube: k, Identity: Identity{Installation: control.UID, Account: types.UID(Executor)}}
	nodes := &core.NodeList{Items: []core.Node{{ObjectMeta: meta.ObjectMeta{UID: "node"}, Status: core.NodeStatus{Addresses: []core.NodeAddress{{Type: core.NodeInternalIP, Address: "10.0.0.1"}}}}}}
	_, err := e.entrySources(t.Context(), spaces, nodes.Items)
	require.Error(t, err, "cannot use an unguarded scope")
	authority, hash, err := (access.Registry{Client: k}).Platform(t.Context(), control.UID)
	require.NoError(t, err)
	require.NoError(t, k.Tracker().Add(&reg.ValidatingWebhookConfiguration{ObjectMeta: meta.ObjectMeta{Name: access.GuardName, Annotations: authority.Pins(control.UID, hash)}, Webhooks: []reg.ValidatingWebhook{{Name: "objects.access.olares.io"}}}))
	state := networkState{}
	state.invalidateNodes(&changeSet{}, nodes, nil)
	got, err := e.entrySources(t.Context(), spaces, nodes.Items)
	require.NoError(t, err)
	require.Equal(t, []string{"10.0.0.1"}, got)
	nodes.Items[0].Status.Addresses[0].Address = "10.0.0.2"
	var batch changeSet
	state.invalidateNodes(&batch, nodes, nil)
	require.False(t, batch.all)
	require.Equal(t, []string{"os-gateway"}, batch.names.UnsortedList())
	got, err = e.entrySources(t.Context(), spaces, nodes.Items)
	require.NoError(t, err)
	require.Equal(t, []string{"10.0.0.2"}, got)
	spaces[1].UID = "replacement"
	_, err = e.entrySources(t.Context(), spaces, nodes.Items)
	require.ErrorContains(t, err, "unbound gateway")
	spaces[0].DeletionTimestamp = &meta.Time{}
	got, err = e.entrySources(t.Context(), spaces, nodes.Items)
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestHelmReceiptIgnoresUnselectedNamespace(t *testing.T) {
	e := executor{Identity: Identity{Installation: "install", Revision: "rev"}}
	var err error
	e.catalog, err = Load()
	require.NoError(t, err)
	const ns = "os-framework"
	scope := core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, UID: "uid"}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	p := net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "example", Namespace: ns, UID: "source", ResourceVersion: "123", Labels: map[string]string{ManagedBy: "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": ns, "meta.helm.sh/release-namespace": ns}}}
	p.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
	p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{{PodSelector: &meta.LabelSelector{MatchLabels: map[string]string{"app": "allowed"}}}}, Ports: []net.NetworkPolicyPort{{Port: ptr.To(intstr.FromInt(9000))}}}}
	cm := &core.ConfigMap{}
	_, raw, err := e.components(cm, []core.Namespace{scope}, map[string]*net.NetworkPolicyList{ns: {Items: []net.NetworkPolicy{p}}}, changeSet{all: true})
	require.NoError(t, err)
	cm.Data = map[string]string{inventoryKey: raw, inventoryHash: digest(raw)}
	var batch changeSet
	batch.enqueue("os-platform")
	c, next, err := e.components(cm, nil, nil, batch)
	require.NoError(t, err)
	require.Equal(t, raw, next)
	require.Len(t, c.components[ns], 1)
	batch.enqueue(ns)
	_, _, err = e.components(cm, []core.Namespace{scope}, nil, batch)
	require.ErrorContains(t, err, "missing policy inventory")
	scope.UID = "replacement"
	c, _, err = e.components(cm, []core.Namespace{scope}, map[string]*net.NetworkPolicyList{ns: {}}, batch)
	require.NoError(t, err)
	require.Empty(t, c.components[ns])
}

type routeSnapshot struct {
	client.Reader
	routes route.SharedRouteRegistryList
}

func (r routeSnapshot) List(_ context.Context, dst client.ObjectList, _ ...client.ListOption) error {
	list, ok := dst.(*route.SharedRouteRegistryList)
	if !ok {
		return fmt.Errorf("unexpected dependency list %T", dst)
	}
	*list = r.routes
	return nil
}

func TestScopedServiceReadsAndWithdrawal(t *testing.T) {
	spaces := tenantScopes(2)
	ns := spaces[0].Name
	r := route.SharedRouteRegistry{ObjectMeta: meta.ObjectMeta{Name: "registration", UID: "registration", Namespace: "os-gateway"}}
	r.Spec.HostPatterns = []string{"test.example"}
	r.Spec.Upstream.ServiceName = "upstream"
	r.Spec.Upstream.ServiceNamespace = ns
	other := *r.DeepCopy()
	other.Spec.Upstream.ServiceNamespace = spaces[1].Name
	other.UID = "other"
	reader := routeSnapshot{routes: route.SharedRouteRegistryList{ListMeta: meta.ListMeta{ResourceVersion: "1"}, Items: []route.SharedRouteRegistry{r, r, other}}}
	svc := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "upstream", Namespace: ns, UID: "upstream"}, Spec: core.ServiceSpec{Selector: map[string]string{"app": "api"}, Ports: []core.ServicePort{{Port: 9000}}}}
	k := fake.NewClientset(svc, &spaces[0], &spaces[1])
	e := executor{kube: k, reader: reader}
	var batch changeSet
	batch.enqueue(ns)
	batch.enqueue("deleted")
	selected, err := e.namespaces(t.Context(), batch, &networkState{})
	require.NoError(t, err)
	require.Len(t, selected, 1)
	k.ClearActions()
	x, err := e.inputs(t.Context(), batch, selected)
	require.NoError(t, err)
	require.Len(t, k.Actions(), 1)
	require.Equal(t, "get", k.Actions()[0].GetVerb())
	require.Equal(t, ns, k.Actions()[0].GetNamespace())
	require.NotEmpty(t, x.routes[ns]["registration"])
	require.Equal(t, x.routes[ns], x.proxyRoutes[ns])
	require.NoError(t, k.CoreV1().Services(ns).Delete(t.Context(), svc.Name, meta.DeleteOptions{}))
	x, err = e.inputs(t.Context(), batch, selected)
	require.NoError(t, err)
	require.Empty(t, x.routes)
	reader.routes.Continue = "more"
	e.reader = reader
	_, err = e.inputs(t.Context(), batch, selected)
	require.ErrorContains(t, err, "partial dependency")
	k.ClearActions()
	for _, name := range []string{UpstreamIngress, ProxyIngress} {
		live := &net.NetworkPolicyList{Items: []net.NetworkPolicy{{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns}}}}
		stable, blocked := e.applySpace(t.Context(), &spaces[0], networkSnapshot{dependencyErr: err}, live)
		require.False(t, stable)
		require.ErrorIs(t, blocked, err)
	}
	require.Empty(t, k.Actions())
}

func TestRevalidateJWKSEndpointOnPortChange(t *testing.T) {
	k := fake.NewClientset()
	e := executor{kube: k, Identity: Identity{JWKS: 8444}}
	const ns = "os-framework"
	check := func(port int32, want string) {
		t.Helper()
		got, err := e.jwksPort(t.Context())
		if want != "" {
			require.ErrorContains(t, err, want)
		} else {
			require.NoError(t, err)
		}
		require.Equal(t, port, got)
	}
	check(8444, "")
	svc := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "caller-jwt-jwks", Namespace: ns, UID: "issuer", Labels: map[string]string{ManagedBy: "app-service"}, Annotations: map[string]string{"gateway.olares.io/jwks-listen-port": "9444"}}, Spec: core.ServiceSpec{Selector: map[string]string{"tier": "app-service"}, Ports: []core.ServicePort{{Name: "https", Protocol: core.ProtocolTCP, Port: 443, TargetPort: intstr.FromString("jwks")}}}}
	require.NoError(t, k.Tracker().Add(svc))
	slice := discovery.EndpointSlice{ObjectMeta: meta.ObjectMeta{Name: "issuer", Namespace: ns, Labels: map[string]string{discovery.LabelManagedBy: "endpointslice-controller.k8s.io", discovery.LabelServiceName: svc.Name}, OwnerReferences: []meta.OwnerReference{{UID: "previous", Controller: ptr.To(true)}}}, Ports: []discovery.EndpointPort{{Name: ptr.To("https"), Port: ptr.To(int32(9444)), Protocol: ptr.To(core.ProtocolTCP)}}, Endpoints: []discovery.Endpoint{{TargetRef: &core.ObjectReference{UID: "pod", Kind: "Pod", Namespace: ns}}}}
	list := &discovery.EndpointSliceList{ListMeta: meta.ListMeta{ResourceVersion: "1"}}
	k.PrependReactor("list", "endpointslices", func(kt.Action) (bool, runtime.Object, error) {
		list.Items = []discovery.EndpointSlice{slice}
		return true, list.DeepCopy(), nil
	})
	check(0, "waiting for JWKS")
	slice.OwnerReferences[0].UID = svc.UID
	check(9444, "")
	slice.Endpoints[0].Conditions.Ready = ptr.To(false)
	check(0, "waiting for JWKS")
	slice.Endpoints[0].Conditions.Ready = ptr.To(true)
	slice.Ports[0].Port = ptr.To(int32(8444))
	check(0, "disagree")
	slice.Endpoints[0].TargetRef.Namespace = "other"
	check(0, "invalid JWKS endpoint")
	list.Continue = "more"
	check(0, "incomplete JWKS")
}

// Use the same production compiler, inventory checks and write comparison
// on both paths. Input snapshots are preloaded; this isolates planning cost.
func BenchmarkNetworkPolicyRepair(b *testing.B) {
	c, err := Load()
	require.NoError(b, err)
	k := fake.NewClientset()
	spaces := tenantScopes(256)
	lists := make([]net.NetworkPolicyList, len(spaces))
	for i := range spaces {
		plan, err := c.Plan(Inputs{Namespace: &spaces[i], JWKS: 8444}, "install")
		require.NoError(b, err)
		lists[i].ResourceVersion = "1"
		for _, p := range plan.policies {
			p.UID = types.UID(p.Name)
			p.ResourceVersion = "1"
			lists[i].Items = append(lists[i].Items, *p)
		}
	}
	for _, size := range []int{1, len(spaces)} {
		b.Run(fmt.Sprintf("scopes-%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for i := range size {
					plan, e := c.Plan(Inputs{Namespace: &spaces[i], JWKS: 8444}, "install")
					if e != nil {
						b.Fatal(e)
					}
					stable, e := plan.apply(b.Context(), k, &lists[i])
					if e != nil || !stable {
						b.Fatalf("inconsistent plan %v", e)
					}
				}
			}
			require.Empty(b, k.Actions())
		})
	}
}
