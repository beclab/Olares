package security_test

import (
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func TestNewSharedLinkerdControlPlaneIngressNetworkPolicy(t *testing.T) {
	in := sharedInputs()
	in.ProxyRoutes = map[string]string{"route": "proof"}
	p := policies(t, in)[network.ProxyIngress]
	require.Equal(t, network.ProxyIngress, p.Name)
	require.Equal(t, in.Namespace.Name, p.Namespace)
	require.Empty(t, p.Spec.PodSelector.MatchLabels)
	require.Equal(t, []meta.LabelSelectorRequirement{{Key: "linkerd.io/control-plane-ns", Operator: meta.LabelSelectorOpNotIn, Values: []string{"os-mesh"}}}, p.Spec.PodSelector.MatchExpressions)
	require.Len(t, p.Spec.Ingress, 1)
	require.Len(t, p.Spec.Ingress[0].From, 1)
	require.Equal(t, map[string]string{core.LabelMetadataName: "os-mesh"}, p.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels)
	require.NotContains(t, policies(t, sharedInputs()), network.ProxyIngress)
}
