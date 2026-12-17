package network

import (
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func TestEntryNetworkPlan(t *testing.T) {
	nodes := []core.Node{{ObjectMeta: meta.ObjectMeta{UID: "live"}, Status: core.NodeStatus{Addresses: []core.NodeAddress{{Type: core.NodeInternalIP, Address: "10.2.0.5"}, {Type: core.NodeExternalIP, Address: "192.0.2.9"}}}}}
	hosts := enrolledNodeAddresses([]string{"192.0.2.9", "10.2.0.5", "10.2.0.6", "10.2.0.5"}, nodes)
	require.Equal(t, []string{"10.2.0.5"}, hosts)
	space := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-gateway", UID: "gateway"}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	catalog, err := Load()
	require.NoError(t, err)
	in := Inputs{Namespace: space, Gateway: true, EntryHosts: hosts}
	plan, err := catalog.Plan(in, "installation")
	require.NoError(t, err)
	p := plan.policies["entry-l4"]
	require.NotNil(t, p)
	require.Equal(t, Executor, p.Labels[ManagedBy])
	require.Equal(t, "gateway", p.Labels[ScopeLabel])
	require.Equal(t, "installation", p.Annotations[InstallationKey])
	require.Len(t, p.Spec.Ingress, 1)
	require.Len(t, p.Spec.Ingress[0].From, 1)
	require.Equal(t, "10.2.0.5/32", p.Spec.Ingress[0].From[0].IPBlock.CIDR)
	require.Len(t, p.Spec.Ingress[0].Ports, 2)
	require.Equal(t, int32(8443), p.Spec.Ingress[0].Ports[0].Port.IntVal)
	require.Equal(t, int32(9444), p.Spec.Ingress[0].Ports[1].Port.IntVal)
	k := fake.NewClientset(space)
	api := k.NetworkingV1().NetworkPolicies(space.Name)
	list := &net.NetworkPolicyList{ListMeta: meta.ListMeta{ResourceVersion: "1"}}
	for _, policy := range plan.policies {
		v := policy.DeepCopy()
		v.UID = types.UID("id-" + policy.Name)
		v.ResourceVersion = "1"
		require.NoError(t, k.Tracker().Add(v))
		list.Items = append(list.Items, *v)
	}
	nodes[0].DeletionTimestamp = &meta.Time{}
	in.EntryHosts = enrolledNodeAddresses(hosts, nodes)
	next, err := catalog.Plan(in, "installation")
	require.NoError(t, err)
	require.NotContains(t, next.policies, "entry-l4")
	stable, err := next.apply(t.Context(), k, list)
	require.NoError(t, err)
	require.False(t, stable)
	remaining, err := api.List(t.Context(), meta.ListOptions{})
	require.NoError(t, err)
	require.Len(t, remaining.Items, len(plan.policies)-1)
	for _, item := range remaining.Items {
		require.NotEqual(t, "entry-l4", item.Name)
	}
}
