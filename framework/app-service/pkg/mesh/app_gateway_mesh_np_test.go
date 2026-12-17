package mesh

import (
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	"os"
	"sigs.k8s.io/yaml"
	"testing"
)

func TestEnsureAppGatewayMeshNetworkPolicies(t *testing.T) {
	read := func(ns string) net.NetworkPolicy {
		t.Helper()
		data, err := os.ReadFile("../../../app-gateway/.olares/config/cluster/deploy/app-gateway-mesh-np-" + ns + ".yaml")
		require.NoError(t, err)
		var p net.NetworkPolicy
		require.NoError(t, yaml.UnmarshalStrict(data, &p))
		require.Equal(t, ns, p.Namespace)
		require.Equal(t, "app-gateway-mesh-np", p.Name)
		require.Equal(t, "linkerd-mesh", p.Labels["app.kubernetes.io/component"])
		require.Equal(t, []net.PolicyType{net.PolicyTypeIngress}, p.Spec.PolicyTypes)
		require.Len(t, p.Spec.Ingress, 1)
		return p
	}
	mesh := read("os-mesh").Spec.Ingress[0]
	require.Len(t, mesh.From, 4)
	for i, labels := range []map[string]string{{core.LabelMetadataName: "os-gateway"}, {core.LabelMetadataName: "os-mesh-viz"}, {security.NamespaceSharedLabel: "true"}, {security.NamespaceInClusterCallerLabel: "true"}} {
		require.Equal(t, labels, mesh.From[i].NamespaceSelector.MatchLabels)
	}
	require.Len(t, mesh.Ports, 5)
	for i, n := range []int32{8080, 8086, 8090, 9443, 443} {
		require.Equal(t, n, mesh.Ports[i].Port.IntVal)
		require.Equal(t, core.ProtocolTCP, *mesh.Ports[i].Protocol)
	}
	gw := read("os-gateway").Spec.Ingress[0]
	require.Len(t, gw.From, 1)
	require.Equal(t, "os-mesh", gw.From[0].NamespaceSelector.MatchLabels[core.LabelMetadataName])
}
