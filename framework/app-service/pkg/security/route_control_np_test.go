package security_test

import (
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestIsRouteControlManagedNP(t *testing.T) {
	in := sharedInputs()
	in.Routes = map[string]string{"route": "proof"}
	p := policies(t, in)[network.UpstreamIngress]
	p.Annotations[network.InstallationKey] = "installation"
	require.True(t, network.ReadyForRoute(&p, in.Namespace, "route", "proof"))
	for _, label := range []string{"route-control", "app-service", "", "another-controller"} {
		wrong := p.DeepCopy()
		wrong.Labels[network.ManagedBy] = label
		require.False(t, network.ReadyForRoute(wrong, in.Namespace, "route", "proof"))
	}
	require.False(t, network.ReadyForRoute(&p, in.Namespace, "route", "stale"))
	p.Spec.Ingress = nil
	require.False(t, network.ReadyForRoute(&p, in.Namespace, "route", "proof"))
}

func TestIsCallerJWTManagedNPAndExternal(t *testing.T) {
	in := sharedInputs()
	in.Routes = map[string]string{"route": "proof"}
	for _, name := range []string{network.KeysIngress, "app-gateway-mesh-np"} {
		p := policies(t, in)[network.UpstreamIngress]
		p.Name = name
		p.Annotations[network.InstallationKey] = "installation"
		require.False(t, network.ReadyForRoute(&p, in.Namespace, "route", "proof"))
	}
}
