package routecontrol

import (
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func gatewayPolicy(t *testing.T, enabled bool) *net.NetworkPolicy {
	t.Helper()
	c, err := network.Load()
	require.NoError(t, err)
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-gateway", UID: "gateway"}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	list, err := c.Compile(network.Inputs{Namespace: ns, Gateway: enabled, Callers: map[string][]string{"alice": {"alice-app"}}, Tunnels: []string{"10.0.0.1/32"}})
	require.NoError(t, err)
	for i := range list {
		if list[i].Name == network.GatewayIngress {
			return &list[i]
		}
	}
	return nil
}

func TestEnsureInClusterCallerIngressNP_creates(t *testing.T) {
	p := gatewayPolicy(t, true)
	require.NotNil(t, p)
	require.Equal(t, network.Executor, p.Labels[network.ManagedBy])
	require.Len(t, p.Spec.Ingress, 2)
	peers := p.Spec.Ingress[0].From
	require.Len(t, peers, 2)
	require.Equal(t, []meta.LabelSelectorRequirement{{Key: security.NamespaceTypeLabel, Operator: meta.LabelSelectorOpIn, Values: []string{"system"}}}, peers[0].NamespaceSelector.MatchExpressions)
	require.Equal(t, map[string]string{security.NamespaceOwnerLabel: "alice"}, peers[1].NamespaceSelector.MatchLabels)
	require.Equal(t, []meta.LabelSelectorRequirement{{Key: core.LabelMetadataName, Operator: meta.LabelSelectorOpIn, Values: []string{"alice-app"}}}, peers[1].NamespaceSelector.MatchExpressions)
	require.Equal(t, []net.NetworkPolicyPeer{{IPBlock: &net.IPBlock{CIDR: "10.0.0.1/32"}}}, p.Spec.Ingress[1].From)
}
func TestEnsureInClusterCallerIngressNP_idempotent(t *testing.T) {
	require.Equal(t, gatewayPolicy(t, true), gatewayPolicy(t, true))
}
func TestGatewayInClusterIngressNPReconciler_gatewayMissing(t *testing.T) {
	require.Nil(t, gatewayPolicy(t, false))
}

func TestApplySharedLinkerdMeshNetworkPolicy_MultiSRRNoDualController(t *testing.T) {
	c, err := network.Load()
	require.NoError(t, err)
	ns := meshSharedNamespace()
	ns.UID = "shared"
	ns.Status.Phase = core.NamespaceActive
	refs := map[string]string{"a": "one", "b": "two"}
	for remaining := 2; remaining >= 0; remaining-- {
		list, err := c.Compile(network.Inputs{Namespace: ns, ProxyRoutes: refs})
		require.NoError(t, err)
		found := 0
		for _, p := range list {
			if p.Name == network.ProxyIngress {
				found++
				require.Empty(t, p.OwnerReferences)
				p.Annotations[network.InstallationKey] = "installation"
				for k, v := range refs {
					require.True(t, network.ReadyForRoute(&p, ns, k, v))
				}
			}
		}
		require.Equal(t, min(remaining, 1), found)
		if remaining == 2 {
			delete(refs, "a")
		} else {
			delete(refs, "b")
		}
	}
}
