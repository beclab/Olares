package network

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestApplicationsReachOnlyTheIntegrationListener(t *testing.T) {
	bind := func(name, owner string, labels map[string]string) Binding {
		ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name, UID: types.UID(name), ResourceVersion: "1", Labels: map[string]string{ScopeLabel: name, core.LabelMetadataName: name}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
		for k, v := range labels {
			ns.Labels[k] = v
		}
		return Binding{Namespace: ns, UID: ns.UID, Owner: owner}
	}
	tenant := func(name string) map[string]string {
		return map[string]string{ownerLabel: "alice", constants.ApplicationInstallUserLabel: "alice", constants.ApplicationNameLabel: name}
	}
	protected := bind("os-protected", "", map[string]string{typeLabel: "protected"})
	player := bind("player-alice", "alice", tenant("player"))
	sharedLabels := tenant("reader")
	sharedLabels[constants.AppSharedLabel] = constants.AppSharedTrue
	reader := bind("reader-shared", "alice", sharedLabels)

	policies, err := dependencies(protected, []Dependency{{player, "integration-app"}, {reader, "integration-shared"}})
	require.NoError(t, err)
	require.Len(t, policies, 1)
	require.Len(t, policies[0].Spec.Ingress, 2)
	for i, source := range []Binding{player, reader} {
		rule := policies[0].Spec.Ingress[i]
		require.Equal(t, namedPorts("integration-in"), rule.Ports)
		require.Equal(t, []net.NetworkPolicyPeer{peer(source, proxy)}, rule.From)
	}

	for _, d := range []Dependency{{player, "integration-shared"}, {reader, "integration-app"}, {player, "infisical-desktop"}} {
		_, err := dependencies(protected, []Dependency{d})
		require.Error(t, err, d.Service)
	}
}
