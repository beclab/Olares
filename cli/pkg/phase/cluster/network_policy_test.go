package cluster

import (
	"testing"

	api "github.com/beclab/Olares/cli/apis/kubekey/v1alpha2"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/k3s"
	"github.com/beclab/Olares/cli/pkg/kubesphere"
	"github.com/beclab/Olares/cli/pkg/plugins/network"
)

func TestK3sControllerInstallAndEnforcementOrder(t *testing.T) {
	r := runtimeOn("")
	var err error
	r.BaseRuntime, err = connector.NewBaseRuntime("np-test", nil, t.TempDir(), "1.12.9", "fixture.log", false, r.Arg.SystemInfo)
	if err != nil {
		t.Fatal(err)
	}
	r.Cluster = &api.ClusterSpec{}
	initK3s, install, cni, gate, platform := -1, -1, -1, -1, -1
	for i, step := range NewK3sCreateClusterPhase(r, nil) {
		switch s := step.(type) {
		case *k3s.InitClusterModule:
			initK3s = i
		case *networkPolicyModule:
			if s.wait {
				gate = i
			} else {
				install = i
			}
		case *network.DeployNetworkPluginModule:
			cni = i
		case *kubesphere.DeployModule:
			platform = i
		}
	}
	if initK3s < 0 || install != initK3s+1 || cni <= install || gate != cni+1 || platform <= gate {
		t.Fatalf("unexpected lifecycle order: K3s=%d controller=%d CNI=%d gate=%d KubeSphere=%d", initK3s, install, cni, gate, platform)
	}
}
