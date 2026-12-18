package projection

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func meshed(labels map[string]string) *metav1.LabelSelector {
	m := maps.Clone(labels)
	m[meshLabel] = "os-mesh"
	return &metav1.LabelSelector{MatchLabels: m}
}

func TestMeshIngress(t *testing.T) {
	p := meshIngress("os-framework")
	require.Equal(t, "os-framework", p.Namespace)
	raw, err := json.Marshal(p.Spec)
	require.NoError(t, err)
	require.JSONEq(t, `{"podSelector":{"matchLabels":{"linkerd.io/control-plane-ns":"os-mesh"}},"policyTypes":["Ingress"],"ingress":[{"from":[{"namespaceSelector":{},"podSelector":{"matchLabels":{"linkerd.io/control-plane-ns":"os-mesh"}}}],"ports":[{"port":4143,"protocol":"TCP"}]}]}`, string(raw))
}

func TestProtectedTransport(t *testing.T) {
	const ns = "os-protected"
	policies, err := transports(ns)
	require.NoError(t, err)
	require.Len(t, policies, 2)
	found := false
	for i := range policies {
		p := &policies[i]
		p.UID = types.UID(p.Name)
		p.Labels = map[string]string{"app.kubernetes.io/managed-by": access.Executor, "access.olares.io/network-uid": "ns"}
		p.Annotations = map[string]string{"access.olares.io/network-installation": "install"}
		for _, rule := range p.Spec.Ingress {
			for _, peer := range rule.From {
				if peer.NamespaceSelector != nil && peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] == "os-gateway" {
					require.Equal(t, "infisical-mesh-inbound", p.Name)
					require.Equal(t, "infisical", p.Spec.PodSelector.MatchLabels["app"])
					require.Equal(t, "app-gateway", peer.PodSelector.MatchLabels["gateway.envoyproxy.io/owning-gateway-name"])
					require.Equal(t, "os-mesh", peer.PodSelector.MatchLabels[meshLabel])
					require.Equal(t, transportPorts(4143), rule.Ports)
					found = true
				}
			}
		}
	}
	require.True(t, found)
	ok := &net.NetworkPolicyList{Items: policies}
	validate := func(list *net.NetworkPolicyList) error {
		return ValidateTransport(list, ns, "ns", "install")
	}
	require.NoError(t, validate(ok))
	catalog, err := network.Load()
	require.NoError(t, err)
	live, err := catalog.Compile(network.Inputs{Namespace: &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, UID: "ns"}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}})
	require.NoError(t, err)
	for i := range live {
		live[i].UID = types.UID(live[i].Name)
		live[i].Labels, live[i].Annotations = policies[0].Labels, policies[0].Annotations
	}
	require.NoError(t, validate(&net.NetworkPolicyList{Items: live}))
	require.Error(t, validate(&net.NetworkPolicyList{Items: policies[1:]}))
	broad := ok.DeepCopy()
	broad.Items = append(broad.Items, meshIngress(ns))
	require.Error(t, validate(broad))
	drift := ok.DeepCopy()
	drift.Items[0].Spec.Ingress[0].From = nil
	require.Error(t, validate(drift))
	require.NoError(t, validate(ok))
}
