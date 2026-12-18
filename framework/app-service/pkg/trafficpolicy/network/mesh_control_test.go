package network

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"
)

// Resolve named ports against the shipped Linkerd Pods, including control-plane
// sidecars that must renew identities before the gateway is available.
func TestLinkerdControlPlaneIngress(t *testing.T) {
	c, err := Load()
	require.NoError(t, err)
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-mesh", UID: "mesh"}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	nodes := &core.NodeList{Items: []core.Node{{ObjectMeta: meta.ObjectMeta{UID: "node"}, Status: core.NodeStatus{Addresses: []core.NodeAddress{{Type: core.NodeInternalIP, Address: "10.0.0.1"}, {Type: core.NodeExternalIP, Address: "192.0.2.1"}}}}}}
	state := networkState{}
	hosts := state.invalidateNodes(&changeSet{}, nodes, nil)
	require.Equal(t, []string{"10.0.0.1/32"}, hosts)
	rules, err := c.Compile(Inputs{Namespace: ns, NodeHosts: hosts, Tunnels: []string{"10.1.0.1/32"}})
	require.NoError(t, err)
	require.Len(t, rules, 3)
	raw, err := os.ReadFile("../../../../app-gateway/.olares/config/linkerd/templates/linkerd-control-plane.yaml")
	require.NoError(t, err)
	got := map[string][]int32{}
	for _, doc := range strings.Split(string(raw), "\n---") {
		if !strings.Contains(doc, "kind: Deployment\n") {
			continue
		}
		var dep apps.Deployment
		require.NoError(t, yaml.Unmarshal([]byte(doc), &dep))
		pod := dep.Spec.Template
		require.Equal(t, "os-mesh", pod.Labels["linkerd.io/control-plane-ns"])
		for _, np := range rules {
			sel, err := meta.LabelSelectorAsSelector(&np.Spec.PodSelector)
			require.NoError(t, err)
			if !sel.Matches(labels.Set(pod.Labels)) {
				continue
			}
			for _, r := range np.Spec.Ingress {
				switch np.Name {
				case "mesh-control":
					require.Len(t, r.From, 1)
					require.Equal(t, &meta.LabelSelector{}, r.From[0].NamespaceSelector)
					require.Equal(t, &meta.LabelSelector{MatchLabels: map[string]string{"linkerd.io/control-plane-ns": "os-mesh"}}, r.From[0].PodSelector)
					require.Nil(t, r.From[0].IPBlock)
				case "mesh-webhooks":
					require.Len(t, r.From, 2)
					for i, peer := range r.From {
						require.Nil(t, peer.NamespaceSelector)
						require.Nil(t, peer.PodSelector)
						require.Equal(t, []string{"10.0.0.1/32", "10.1.0.1/32"}[i], peer.IPBlock.CIDR)
					}
				default:
					t.Fatalf("unexpected control plane grant %s", np.Name)
				}
				require.NotEmpty(t, r.Ports)
				for _, p := range r.Ports {
					require.Equal(t, core.ProtocolTCP, *p.Protocol)
					if p.Port.IntVal != 0 {
						require.Equal(t, "mesh-control", np.Name)
						require.Equal(t, int32(4143), p.Port.IntVal)
						found := false
						for _, init := range pod.Spec.InitContainers {
							if init.Name != "linkerd-proxy" {
								continue
							}
							require.Equal(t, core.ContainerRestartPolicyAlways, *init.RestartPolicy)
							for _, port := range init.Ports {
								if port.ContainerPort == p.Port.IntVal {
									found = true
								}
							}
						}
						require.True(t, found)
						key := np.Name + "/" + dep.Name
						got[key] = append(got[key], p.Port.IntVal)
						continue
					}
					require.NotEmpty(t, p.Port.StrVal)
					for _, container := range pod.Spec.Containers {
						for _, port := range container.Ports {
							if port.Name == p.Port.StrVal {
								key := np.Name + "/" + dep.Name
								got[key] = append(got[key], port.ContainerPort)
							}
						}
					}
				}
			}
		}
	}
	require.Equal(t, map[string][]int32{
		"mesh-control/linkerd-identity":        {8080, 4143},
		"mesh-control/linkerd-destination":     {8086, 8090, 4143},
		"mesh-webhooks/linkerd-proxy-injector": {8443},
		"mesh-webhooks/linkerd-destination":    {8443, 9443},
	}, got)
	// A missing node inventory must not turn an empty peer list into allow-all.
	plan, err := c.Plan(Inputs{Namespace: ns}, "install")
	require.NoError(t, err)
	require.Empty(t, plan.policies["mesh-webhooks"].Spec.Ingress)
	require.Empty(t, plan.policies["others-np"].Spec.Ingress)
}

// A partial reconcile can see an old receipt before the namespace watch.
func TestGatewayGrantCannotReturnFromHelmReceipt(t *testing.T) {
	cat, err := Load()
	require.NoError(t, err)
	e := executor{catalog: cat, Identity: Identity{Installation: "installation", Revision: "current"}}
	state := helmInventory{Installation: e.Installation, Revision: "previous", Grants: map[string]helmGrant{}}
	for _, ns := range []string{"os-gateway", "os-mesh"} {
		p := net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "app-gateway-mesh-np", Namespace: ns}}
		p.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{{NamespaceSelector: &meta.LabelSelector{MatchLabels: map[string]string{core.LabelMetadataName: "os-gateway"}}}}}}
		state.Grants[ns+"/"+p.Name] = helmGrant{Policy: p, Scope: "scope", Source: "source", Revision: state.Revision}
	}
	raw, err := json.Marshal(state)
	require.NoError(t, err)
	cm := &core.ConfigMap{Data: map[string]string{inventoryKey: string(raw), inventoryHash: digest(string(raw))}}
	var batch changeSet
	batch.enqueue("os-platform")
	c, updated, err := e.components(cm, nil, nil, batch)
	require.NoError(t, err)
	require.Empty(t, c.components)
	require.NotContains(t, updated, "app-gateway-mesh-np")
}
