package utils

import (
	"testing"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/stretchr/testify/assert"
)

// TestDeclaredAgent covers the role layouts olares-cli actually produces. It is
// the half of NodeRunsControlPlane that needs no host to answer, and the only
// half that can settle the question on its own: a host's roles state the
// topology the installer intends rather than what the node is running, so only
// worker-without-master is conclusive and everything else goes on to be
// confirmed against the node's etcd unit.
func TestDeclaredAgent(t *testing.T) {
	tests := []struct {
		name     string
		roles    []string
		expected bool
	}{
		{
			// The one conclusive case: joining a worker leaves master.conf in
			// place, so the loader's multi-node branch gives the local host
			// worker without master. No round trip is spent on it.
			name:     "a joined worker is the only certain agent",
			roles:    []string{common.Worker, common.K8s},
			expected: true,
		},
		{
			// pkg/pipelines/prepare_system.go clears the master config first, so
			// pkg/common/loader.go takes its single-node branch and hands out
			// every role — on a machine that may well be destined to be a worker.
			// This is the layout the etcd unit has to arbitrate.
			name:     "prepare and single-node install carry every role",
			roles:    []string{common.Master, common.Worker, common.ETCD, common.Registry, common.K8s},
			expected: false,
		},
		{
			// GetLocalHost() falls through to a host with no roles when the OS
			// hostname stops matching the configured one.
			name:     "an unidentified host is not conclusively an agent",
			roles:    nil,
			expected: false,
		},
		{
			name:     "a master that is not also a worker",
			roles:    []string{common.Master, common.ETCD, common.K8s},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := connector.NewHost()
			for _, role := range tt.roles {
				host.SetRole(role)
			}
			assert.Equal(t, tt.expected, declaredAgent(host))
		})
	}
}

// TestKubeReservedMemoryMi checks the bucket that holds the Kubernetes daemons:
// flat in the size of the machine, and the only one that varies by role.
func TestEtcdMemoryMi(t *testing.T) {
	assert.Equal(t, int64(etcdMemoryMi), EtcdMemoryMi(true))
	assert.Zero(t, EtcdMemoryMi(false))

	// etcd's working set is several times its heap, most of it the bbolt database
	// and write-ahead log it reads through mmap. Protecting only the heap would
	// leave the pages it fsyncs against exposed to reclaim, so the value has to
	// clear a whole working set rather than an anonymous-memory figure.
	assert.Greater(t, EtcdMemoryMi(true), int64(500),
		"must cover etcd's working set, not just its heap")
}

// TestHostDaemonsCoversItsChildren checks the other half of the same hierarchy:
// the two services protected inside system.slice may not together ask for more
// than system.slice itself protects, or the kernel prorates them down and the
// values stop meaning what they say.
func TestHostDaemonsCoversItsChildren(t *testing.T) {
	for _, runsCP := range []bool{true, false} {
		children := K3sMemoryMi(runsCP) + ContainerdMemoryMi() + EtcdMemoryMi(runsCP)
		assert.LessOrEqual(t, children, HostDaemonsMemoryMi(runsCP),
			"controlPlane=%v: the protected units ask for %dMi inside a %dMi slice",
			runsCP, children, HostDaemonsMemoryMi(runsCP))
	}
}
