package network

import (
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Evaluate the union of grants, including unrestricted rules, rather than
// counting policies or checking only the mesh-inbound template.
func TestIngressPartition(t *testing.T) {
	for _, ns := range []string{"os-platform", "os-framework", "os-gateway", "os-protected", "user-space-alice", "notes-alice", "shared-notes"} {
		t.Run(ns, func(t *testing.T) {
			c, err := Load()
			require.NoError(t, err)
			space := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, UID: "ns-id", Labels: map[string]string{}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
			switch ns {
			case "user-space-alice", "notes-alice":
				space.Labels["bytetrade.io/ns-owner"] = "alice"
			case "shared-notes":
				space.Labels["bytetrade.io/ns-shared"] = "true"
			}
			// A future component policy with no target or port restriction.
			candidate := net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "addon", Namespace: ns}, Spec: net.NetworkPolicySpec{
				PolicyTypes: []net.PolicyType{net.PolicyTypeIngress}, Ingress: []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{{PodSelector: &meta.LabelSelector{}}}}},
			}}
			c.components = map[string][]net.NetworkPolicy{ns: {candidate}}
			c.profiles = map[string]policyProfile{ns + "/" + componentPrefix + "addon": componentProfile(&candidate)}
			for k, v := range required {
				c.profiles[k] = v
			}
			in := Inputs{Namespace: space, Gateway: true, JWKS: 8444, Tunnels: []string{"10.0.0.3/32"}, Routes: map[string]string{"entry": "proof"}, ProxyRoutes: map[string]string{"entry": "proof"}}
			out, err := c.Compile(in)
			require.NoError(t, err)
			for _, app := range []string{"files", "integration-api", "infisical", "custom"} {
				target := labels.Set{"linkerd.io/control-plane-ns": "os-mesh", "app": app, "tier": "bfl", "provider": "true", "app.bytetrade.io/middleware": "true"}
				var ports []int32
				isolated, legacy := false, false
				for _, np := range out {
					sel, err := meta.LabelSelectorAsSelector(&np.Spec.PodSelector)
					require.NoError(t, err)
					if np.Name == componentPrefix+"addon" {
						legacy = sel.Matches(labels.Set{})
					}
					if !sel.Matches(target) {
						continue
					}
					isolated = true
					for _, rule := range np.Spec.Ingress {
						require.NotEmpty(t, rule.Ports, np.Name)
						for _, p := range rule.Ports {
							require.NotNil(t, p.Port)
							require.Equal(t, intstr.Int, p.Port.Type)
							require.Nil(t, p.EndPort)
							require.NotNil(t, p.Protocol)
							require.Equal(t, core.ProtocolTCP, *p.Protocol)
							ports = append(ports, p.Port.IntVal)
							if p.Port.IntVal == 4143 {
								require.NotEmpty(t, rule.From)
								for _, peer := range rule.From {
									require.NotNil(t, peer.PodSelector)
									require.Equal(t, "os-mesh", peer.PodSelector.MatchLabels["linkerd.io/control-plane-ns"])
								}
							}
						}
					}
				}
				require.True(t, isolated, "unselected mesh receiver")
				require.True(t, legacy, "lost non-mesh traffic")
				want := []int32{4143}
				if ns == "os-framework" && app == "files" {
					want = append(want, 445)
				}
				if ns == "os-protected" && app != "integration-api" && app != "infisical" {
					want = nil
				}
				require.ElementsMatch(t, want, ports)
			}
			require.Empty(t, c.components[ns][0].Spec.PodSelector.MatchExpressions)
			require.Empty(t, c.policies[UpstreamIngress].Spec.PodSelector.MatchExpressions)
		})
	}
}

func TestTransportExceptionsRejectPeerDrift(t *testing.T) {
	c, err := Load()
	require.NoError(t, err)
	var checked []string
	for _, ns := range []string{"os-framework", "os-gateway"} {
		space := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, UID: "network"}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
		plans, err := c.Compile(Inputs{Namespace: space, Gateway: true, JWKS: 9445, EntryHosts: []string{"10.1.2.3", "fd00::2"}})
		require.NoError(t, err)
		for i := range plans {
			p := &plans[i]
			switch p.Name {
			case KeysIngress, "files-np", "entry-l4":
				checked = append(checked, p.Name)
			default:
				require.False(t, MatchesTransportException(p))
				continue
			}
			require.True(t, MatchesTransportException(p), p.Name)
			for _, change := range []func(*net.NetworkPolicy){
				func(q *net.NetworkPolicy) {
					q.Spec.Ingress[0].From = []net.NetworkPolicyPeer{{NamespaceSelector: &meta.LabelSelector{}}}
				},
				func(q *net.NetworkPolicy) { q.Spec.PodSelector = meta.LabelSelector{} },
				func(q *net.NetworkPolicy) { q.Spec.Ingress[0].Ports[0].Port.IntVal = 6755 },
				func(q *net.NetworkPolicy) { q.Spec.Ingress[0].Ports = nil },
				func(q *net.NetworkPolicy) { q.Annotations[TemplateKey] = "previous" },
				func(q *net.NetworkPolicy) { q.Spec.Ingress[0].From[0].IPBlock = &net.IPBlock{CIDR: "10.1.2.3/24"} },
			} {
				q := p.DeepCopy()
				change(q)
				require.False(t, MatchesTransportException(q), q.Name)
			}
		}
	}
	require.ElementsMatch(t, []string{KeysIngress, "files-np", "entry-l4"}, checked)
}
