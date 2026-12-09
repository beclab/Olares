package v1beta2

import (
	"testing"

	"github.com/beclab/Olares/cli/apis/kubekey/v1alpha2"
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/stretchr/testify/require"
)

type memoryTestHost struct{ connector.Host }

func (memoryTestHost) SudoPrefixIfNecessary(cmd string) string { return cmd }
func (memoryTestHost) ExecExt(string, bool, bool) (string, int, error) {
	return "SystemdCgroup = true", 0, nil
}

type memoryTestRuntime struct{ connector.Runtime }

func (memoryTestRuntime) GetRunner() *connector.Runner {
	return &connector.Runner{Host: memoryTestHost{}}
}

func TestKubeadmMemoryPolicy(t *testing.T) {
	conf := &common.KubeConf{Cluster: &v1alpha2.ClusterSpec{}, Arg: &common.Argument{SwapConfig: &common.SwapConfig{}}}
	conf.Cluster.Network.KubeServiceCIDR = "10.233.0.0/18"
	conf.Cluster.Kubernetes.ContainerManager = common.Containerd
	settings := GetKubeletConfiguration(memoryTestRuntime{}, conf, "", false)
	for key, pair := range map[string][2]string{
		"kubeReserved":           {"memory", "3Gi"},
		"systemReserved":         {"memory", "2560Mi"},
		"evictionHard":           {"memory.available", "1Gi"},
		"evictionMinimumReclaim": {"memory.available", "512Mi"},
	} {
		require.Equal(t, pair[1], settings[key].(map[string]string)[pair[0]], key)
	}
	require.Equal(t, "5m", settings["evictionPressureTransitionPeriod"])
	require.NotContains(t, settings, "evictionSoft")
}
