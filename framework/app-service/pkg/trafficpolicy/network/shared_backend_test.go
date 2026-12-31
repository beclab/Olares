package network

import (
	"maps"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

func TestSharedBackendMeshTransport(t *testing.T) {
	for _, kind := range []string{"shared", "shared subchart"} {
		t.Run(kind, func(t *testing.T) {
			ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{
				Name: "llama-shared", UID: "install-ns",
				Labels: map[string]string{
					core.LabelMetadataName: "llama-shared", ScopeLabel: "install-ns",
					ownerLabel: "alice", constants.ApplicationInstallUserLabel: "alice",
					constants.ApplicationNameLabel: "llama", security.NamespaceSharedLabel: "true",
				},
			}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
			if kind == "shared" {
				ns.Labels[constants.AppSharedLabel] = constants.AppSharedTrue
			}
			in := Inputs{Target: Binding{Namespace: ns, UID: ns.UID, Owner: "alice"}, State: Complete,
				Nodes: &core.NodeList{}, Workload: &WorkloadScope{SharedChart: kind == "shared subchart"}}
			plan, err := Compile(in)
			require.NoError(t, err)

			// llm-init is both the gateway entrance and the caller of llama.cpp.
			front := labels.Set{
				"io.bytetrade.app": "true", constants.ApplicationNameLabel: "llama",
				constants.ApplicationOwnerLabel: "alice", meshLabel: "os-mesh",
				constants.AppSharedEntrancesLabel: "true", "io.kompose.service": "llm-init",
			}
			engine := maps.Clone(front)
			engine[constants.AppSharedEntrancesLabel], engine["io.kompose.service"] = "false", "llamacpp"

			// Check the union of ingress grants, including the legacy policies.
			var backend, entrance []net.NetworkPolicy
			for _, p := range plan {
				if len(p.Spec.Ingress) == 0 {
					continue
				}
				sel, err := meta.LabelSelectorAsSelector(&p.Spec.PodSelector)
				require.NoError(t, err)
				if sel.Matches(engine) {
					backend = append(backend, p)
				}
				if sel.Matches(front) {
					entrance = append(entrance, p)
				}
			}
			require.Len(t, entrance, 1)
			require.Equal(t, "mesh-inbound", entrance[0].Name)
			require.Equal(t, GatewayTransport(selector{constants.AppSharedEntrancesLabel: "true"}), entrance[0].Spec)
			require.Len(t, backend, 1, "the engine must accept same-application proxy connections")
			p := backend[0]
			require.Equal(t, ns.Name, p.Namespace)
			require.Equal(t, []net.PolicyType{net.PolicyTypeIngress}, p.Spec.PolicyTypes)
			require.Len(t, p.Spec.Ingress, 1)
			rule := p.Spec.Ingress[0]
			require.Equal(t, []net.NetworkPolicyPort{port(core.ProtocolTCP, 4143)}, rule.Ports)
			require.Len(t, rule.From, 1)
			peer := rule.From[0]
			require.Nil(t, peer.NamespaceSelector, "identical labels in other namespaces must not match")
			require.Nil(t, peer.IPBlock)
			from, err := meta.LabelSelectorAsSelector(peer.PodSelector)
			require.NoError(t, err)
			require.True(t, from.Matches(front))
			require.True(t, from.Matches(engine))
			to, err := meta.LabelSelectorAsSelector(&p.Spec.PodSelector)
			require.NoError(t, err)
			for _, key := range []string{meshLabel, "io.bytetrade.app", constants.ApplicationNameLabel, constants.ApplicationOwnerLabel} {
				other := maps.Clone(engine)
				other[key] = "other"
				require.False(t, from.Matches(other), key)
				require.False(t, to.Matches(other), key)
			}
			delete(engine, constants.AppSharedEntrancesLabel)
			require.False(t, to.Matches(engine), "unclassified receivers must stay isolated")

			in.State, in.Workload = Revoked, nil
			withdrawn, err := Compile(in)
			require.NoError(t, err)
			require.Len(t, withdrawn, 1)
			require.Equal(t, "others-np", withdrawn[0].Name)
			require.Empty(t, withdrawn[0].Spec.Ingress)
		})
	}
}
