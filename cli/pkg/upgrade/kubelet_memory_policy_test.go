package upgrade

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestKubeletMemoryPolicyPreservesExistingConfiguration(t *testing.T) {
	const before = `apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
kubeReserved: {cpu: 400m, memory: 1536Mi}
systemReserved: null
evictionHard: {memory.available: 768Mi, nodefs.available: 8%}
evictionSoft: {memory.available: 900Mi, allocatableMemory.available: 1Gi, imagefs.available: 12%}
evictionSoftGracePeriod: {memory.available: 1m, allocatableMemory.available: 1m, imagefs.available: 2m}
evictionMinimumReclaim: {nodefs.available: 1Gi}
evictionPressureTransitionPeriod: 2m
eventRecordQPS: 41
memorySwap: {swapBehavior: LimitedSwap}
clusterDNS: [10.233.0.3]
`
	const expected = `apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
kubeReserved: {cpu: 400m, memory: 3Gi}
systemReserved: {memory: 2560Mi}
evictionHard: {memory.available: 1Gi, nodefs.available: 8%}
evictionSoft: {imagefs.available: 12%}
evictionSoftGracePeriod: {imagefs.available: 2m}
evictionMinimumReclaim: {memory.available: 512Mi, nodefs.available: 1Gi}
evictionPressureTransitionPeriod: 5m
eventRecordQPS: 41
memorySwap: {swapBehavior: LimitedSwap}
clusterDNS: [10.233.0.3]
`
	updated, err := withKubeletMemoryPolicy(before)
	require.NoError(t, err)
	var got, want map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(updated), &got))
	require.NoError(t, yaml.Unmarshal([]byte(expected), &want))
	require.Equal(t, want, got)
	reapplied, err := withKubeletMemoryPolicy(updated)
	require.NoError(t, err)
	require.Equal(t, updated, reapplied)
	for _, invalid := range []string{"", "kind: ConfigMap", "kind: KubeletConfiguration\nkubeReserved: invalid"} {
		_, err := withKubeletMemoryPolicy(invalid)
		require.Error(t, err)
	}
}

func TestLocalKubeadmFilePreservesOtherDocumentsAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kubeadm-config.yaml")
	const cluster = "apiVersion: kubeadm.k8s.io/v1beta4\nkind: ClusterConfiguration\nclusterName: personal\n"
	require.NoError(t, os.WriteFile(path, []byte(cluster+"---\nkind: KubeletConfiguration\neventRecordQPS: 41\nmemorySwap: {swapBehavior: LimitedSwap}\nevictionSoft: {memory.available: 5%}\n"), 0600))
	require.NoError(t, syncKubeadmMemoryFile(path))
	current, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(current), cluster)
	require.Contains(t, string(current), "LimitedSwap")
	require.Contains(t, string(current), "eventRecordQPS: 41")
	require.Contains(t, string(current), "memory.available: 1Gi")
	require.NotContains(t, string(current), "evictionSoft:")
	require.NoError(t, syncKubeadmMemoryFile(path))
	again, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, current, again)
	st, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), st.Mode().Perm())
}
