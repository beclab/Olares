package k3s

import (
	"testing"

	"github.com/beclab/Olares/cli/pkg/core/util"
	"github.com/stretchr/testify/require"
)

func TestK3sMemoryPolicy(t *testing.T) {
	args, _ := util.GetArgs(defaultKubeletArgs(), nil)
	require.Subset(t, args, []string{
		"kube-reserved=cpu=200m,memory=3Gi,ephemeral-storage=1Gi",
		"system-reserved=cpu=200m,memory=2560Mi,ephemeral-storage=1Gi",
		"eviction-hard=memory.available<1Gi,nodefs.available<5%,imagefs.available<5%,pid.available<10%",
		"eviction-minimum-reclaim=memory.available=512Mi",
		"eviction-pressure-transition-period=5m",
	})
	for _, arg := range args {
		require.NotContains(t, arg, "eviction-soft")
	}
}
