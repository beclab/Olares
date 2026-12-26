package security_test

import (
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	"reflect"
	"slices"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"

	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func sharedInputs() network.Inputs {
	return network.Inputs{Namespace: &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "shared-app", UID: "uid", Labels: map[string]string{security.NamespaceSharedLabel: "true", security.NamespaceOwnerLabel: "alice", constants.AppSharedLabel: constants.AppSharedTrue}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}}
}

func policies(t *testing.T, in network.Inputs) map[string]netv1.NetworkPolicy {
	t.Helper()
	catalog, err := network.Load()
	require.NoError(t, err)
	list, err := catalog.Compile(in)
	require.NoError(t, err)
	result := map[string]netv1.NetworkPolicy{}
	for _, p := range list {
		require.NotContains(t, result, p.Name)
		result[p.Name] = p
	}
	return result
}

func TestExcludeSharedEntrancePodsNil(t *testing.T) {
	c, err := network.Load()
	require.NoError(t, err)
	_, err = c.Compile(network.Inputs{})
	require.Error(t, err)
}

func TestExcludeSharedEntrancePodsIdempotent(t *testing.T) {
	in := sharedInputs()
	for range 2 {
		result := policies(t, in)
		for _, key := range []string{"app-np", "shared-np"} {
			p := result[key]
			require.Equal(t, 1, countSharedEntranceNotIn(&p.Spec.PodSelector))
		}
	}
}

func TestAppendNodeTunnelIngressRuleIdempotent(t *testing.T) {
	in := sharedInputs()
	in.Tunnels = []string{"10.0.0.1/32", "10.0.0.2/32"}
	for range 2 {
		np := policies(t, in)["shared-entrance-np"]
		require.Len(t, np.Spec.Ingress, 2)
		require.Len(t, np.Spec.Ingress[1].From, len(in.Tunnels))
		for i, v := range in.Tunnels {
			require.Equal(t, netv1.NetworkPolicyPeer{IPBlock: &netv1.IPBlock{CIDR: v}}, np.Spec.Ingress[1].From[i])
		}
	}
}
func TestAppendNodeTunnelIngressRuleNilAndEmpty(t *testing.T) {
	in := sharedInputs()
	for _, v := range [][]string{nil, {}} {
		in.Tunnels = v
		require.Len(t, policies(t, in)["shared-entrance-np"].Spec.Ingress, 1)
	}
}
func TestNPAppSpaceTemplateUnchanged(t *testing.T) {
	c, err := network.Load()
	require.NoError(t, err)
	in := sharedInputs()
	_, err = c.Compile(in)
	require.NoError(t, err)
	delete(in.Namespace.Labels, constants.AppSharedLabel)
	delete(in.Namespace.Labels, security.NamespaceSharedLabel)
	list, err := c.Compile(in)
	require.NoError(t, err)
	for _, p := range list {
		if p.Name == "app-np" {
			require.Zero(t, countSharedEntranceNotIn(&p.Spec.PodSelector))
			return
		}
	}
	t.Fatal("missing ordinary app policy")
}
func TestSharedNamespacePoliciesExcludeEntrance(t *testing.T) {
	result := policies(t, sharedInputs())
	for _, key := range []string{"app-np", "shared-np"} {
		p := result[key]
		require.Contains(t, p.Spec.PodSelector.MatchExpressions, metav1.LabelSelectorRequirement{Key: constants.AppSharedEntrancesLabel, Operator: metav1.LabelSelectorOpNotIn, Values: []string{"true"}})
	}
	require.Equal(t, "true", result["shared-entrance-np"].Spec.PodSelector.MatchLabels[constants.AppSharedEntrancesLabel])
}

func TestNPSharedEntranceAllowList(t *testing.T) {
	np := policies(t, sharedInputs())["shared-entrance-np"]
	SharedEntranceOSNamespaces := []string{"os-framework", "os-platform", "os-network", "os-gateway", "os-mesh", "os-protected", "os-gpu"}
	const L4ProxyNamespace = "os-network"
	const L4ProxyAppLabel = "l4-bfl-proxy"
	if got := np.Spec.PodSelector.MatchLabels[constants.AppSharedEntrancesLabel]; got != "true" {
		t.Fatalf("podSelector shared-entrance=%q, want true", got)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != netv1.PolicyTypeIngress {
		t.Fatalf("policyTypes=%v, want [Ingress]", np.Spec.PolicyTypes)
	}
	if len(np.Spec.Ingress) != 1 {
		t.Fatalf("ingress rules=%d, want 1", len(np.Spec.Ingress))
	}
	from := np.Spec.Ingress[0].From
	if len(from) != 3 {
		t.Fatalf("from peers=%d, want 3", len(from))
	}
	for i, peer := range from {
		if peer.IPBlock != nil {
			t.Fatalf("peer%d must not set IPBlock, got %+v", i, peer.IPBlock)
		}
	}

	if from[0].PodSelector == nil || from[0].NamespaceSelector != nil {
		t.Fatalf("peer0 should be same-NS empty podSelector, got %+v", from[0])
	}
	if len(from[0].PodSelector.MatchLabels) != 0 || len(from[0].PodSelector.MatchExpressions) != 0 {
		t.Fatalf("peer0 podSelector must be empty, got %+v", from[0].PodSelector)
	}

	nsSel := from[1].NamespaceSelector
	if nsSel == nil || from[1].PodSelector != nil {
		t.Fatalf("peer1 should be os-* namespaceSelector only, got %+v", from[1])
	}
	if len(nsSel.MatchExpressions) != 1 {
		t.Fatalf("peer1 matchExpressions=%d, want 1", len(nsSel.MatchExpressions))
	}
	expr := nsSel.MatchExpressions[0]
	if expr.Key != "kubernetes.io/metadata.name" || expr.Operator != metav1.LabelSelectorOpIn {
		t.Fatalf("peer1 expression key/op = %s %s", expr.Key, expr.Operator)
	}
	if !reflect.DeepEqual(expr.Values, SharedEntranceOSNamespaces) {
		t.Fatalf("peer1 In values=%v, want %v", expr.Values, SharedEntranceOSNamespaces)
	}
	if slices.Contains(expr.Values, "os-mesh-viz") {
		t.Fatal("peer1 must not include os-mesh-viz")
	}

	if from[2].NamespaceSelector == nil || from[2].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != L4ProxyNamespace {
		t.Fatalf("peer2 ns should be %s, got %+v", L4ProxyNamespace, from[2])
	}
	if from[2].PodSelector == nil || from[2].PodSelector.MatchLabels["app"] != L4ProxyAppLabel {
		t.Fatalf("peer2 pod should be app=%s, got %+v", L4ProxyAppLabel, from[2].PodSelector)
	}
	if isEmptyIngressRule(np.Spec.Ingress[0]) {
		t.Fatal("shared-entrance-np must not use empty {} allow-all")
	}
}

func countSharedEntranceNotIn(sel *metav1.LabelSelector) int {
	n := 0
	for _, expr := range sel.MatchExpressions {
		if expr.Key == constants.AppSharedEntrancesLabel && expr.Operator == metav1.LabelSelectorOpNotIn {
			n++
		}
	}
	return n
}

func isEmptyIngressRule(rule netv1.NetworkPolicyIngressRule) bool {
	return len(rule.From) == 0 && len(rule.Ports) == 0
}
