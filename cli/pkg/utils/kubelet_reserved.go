package utils

import (
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/logger"
)

// The fixed node policy is shared by k3s and kubeadm. Memory.min protection
// for individual host services below still depends on the node role.
const (
	NodeKubeReservedMemory       = "3Gi"
	NodeSystemReservedMemory     = "2560Mi"
	NodeHardEvictionMemory       = "1Gi"
	NodeMinimumReclaimMemory     = "512Mi"
	NodePressureTransitionPeriod = "5m"
)

const (
	// k3sServerMemoryMi carries the API server, scheduler, controller managers
	// and kubelet. This is the one daemon cost that does creep up with the size
	// of the cluster, so it is set above where a large one lands rather than at
	// where a small one does. etcd is not in here: Olares runs it as its own
	// unit, see below.
	k3sServerMemoryMi = 2048

	// k3sAgentMemoryMi is kubelet and kube-proxy only, an order of magnitude
	// less than a server.
	k3sAgentMemoryMi = 256

	// containerdMemoryMi covers containerd and every containerd-shim, which
	// share its cgroup, so this one does grow with pod count.
	containerdMemoryMi = 512

	// etcdMemoryMi covers the datastore, which on Olares is a standalone
	// etcd.service rather than the one embedded in k3s: k3s-server holds client
	// connections to 127.0.0.1:2379 and /registry lives in that etcd, while
	// k3s's own db/etcd directory holds nothing but a name file.
	//
	// Sized against etcd's whole working set rather than its heap, which is the
	// smaller part of it: the bbolt database and the write-ahead log are read
	// through mmap, so they are file-backed, and losing them to reclaim puts a
	// disk read in front of every write etcd fsyncs.
	etcdMemoryMi = 512

	// otherHostDaemonsMemoryMi is journald, sshd, olaresd and the JuiceFS client.
	//
	// They are reserved for but deliberately not protected: none of them is on
	// the path that relieves memory pressure, so losing one to swap costs
	// latency rather than the cluster. Note that sitting inside a protected
	// system.slice does not protect them by itself, since a child with
	// memory.min=0 draws nothing from protection its parent has not handed down.
	otherHostDaemonsMemoryMi = 256
)

// etcdUnitPath is the unit pkg/etcd/module.go's GenerateETCDService writes, and
// the evidence NodeRunsControlPlane confirms a declared master against.
const etcdUnitPath = "/etc/systemd/system/etcd.service"

// NodeRunsControlPlane reports whether a node should be sized for a k3s server.
//
// The roles on a host describe the topology the installer intends rather than
// what the node is running, and they are conclusive in one direction only.
// Worker without master is certain: that layout comes from the multi-node branch
// of pkg/common/loader.go, which is reached only when a master address was
// configured, meaning this host was told to join one.
//
// Master on its own is the weaker claim, because routine commands hand it to
// machines that are not one:
//
//   - olares-cli prepare clears the master config before building the runtime
//     (pkg/pipelines/prepare_system.go), so the loader takes its single-node
//     branch and gives the local host every role, master included — on every
//     machine, including one about to become a worker.
//   - A worker whose master.conf has gone missing falls back to that same
//     all-roles layout, and that is what upgrade then sees.
//   - GetLocalHost() hands back a host with no roles at all when the OS hostname
//     does not match the configured one.
//
// A declared master is therefore confirmed against the node itself. Olares always
// installs its own etcd, always as a unit of its own, and only on control-plane
// nodes — GenerateETCDService in pkg/etcd/module.go targets the etcd role alone.
// It is also in place before every path that reaches this code:
// etcd.ConfigureModule precedes k3s.InitClusterModule, k3s.JoinNodesModule and
// kubernetes.InitKubernetesModule in pkg/phase/cluster/create_cluster.go, while
// the change-ip and upgrade paths only regenerate the unit of a node that is
// already installed. So a missing etcd.service means this node is not a control
// plane.
//
// Failing to look, on the other hand, says nothing either way, and is answered
// with control plane because the two mistakes are not equal: sizing an agent as a
// server costs that worker schedulable memory, while sizing a server as an agent
// under-reserves the control plane by the same amount, and that is the failure
// this calculation exists to prevent.
func NodeRunsControlPlane(runtime connector.Runtime) bool {
	if declaredAgent(runtime.RemoteHost()) {
		return false
	}
	exists, err := runtime.GetRunner().FileExist(etcdUnitPath)
	if err != nil {
		logger.Warnf("failed to look for %s, sizing this node as a control plane: %v", etcdUnitPath, err)
		return true
	}
	return exists
}

// declaredAgent reports whether a host's roles say it is certainly not a control
// plane. It is the half of NodeRunsControlPlane that needs no host to answer.
func declaredAgent(host connector.Host) bool {
	return host.IsRole(common.Worker) && !host.IsRole(common.Master)
}

// HostDaemonsMemoryMi is the part of the reserve that host daemons hold as
// anonymous memory, and so the value for system.slice's memory.min.
//
// It deliberately excludes the kernel's share: slab and page tables are charged
// to no cgroup, so protecting them through system.slice is not possible and
// counting them there would only overcommit the protection.
func HostDaemonsMemoryMi(runsControlPlane bool) int64 {
	return K3sMemoryMi(runsControlPlane) + containerdMemoryMi +
		EtcdMemoryMi(runsControlPlane) + otherHostDaemonsMemoryMi
}

// EtcdMemoryMi is the memory.min for etcd.service, and zero on a node that does
// not run one.
//
// Of everything protected here this is the one least able to tolerate being
// swapped. etcd fsyncs its write-ahead log on the path of every write and holds
// a 100ms heartbeat against a 1s election timeout, so paging it back in does not
// slow the cluster down so much as it takes the API server away: the leader
// misses heartbeats, an election starts, and every write blocks until it ends.
//
// It also cannot be left out of the set while its siblings are in it. Protection
// does not reduce how much the kernel has to reclaim, only where it takes it
// from, so protecting k3s and containerd and not etcd aims reclaim at etcd.
func EtcdMemoryMi(runsControlPlane bool) int64 {
	if !runsControlPlane {
		return 0
	}
	return etcdMemoryMi
}

// K3sMemoryMi is the memory.min for k3s.service. A server carries the control
// plane; an agent is only kubelet and kube-proxy.
func K3sMemoryMi(runsControlPlane bool) int64 {
	if runsControlPlane {
		return k3sServerMemoryMi
	}
	return k3sAgentMemoryMi
}

// ContainerdMemoryMi is the memory.min for containerd.service.
//
// Every containerd-shim shares this cgroup, and a shim is what actually stops a
// container, so this is on the path kubelet takes to evict. Letting the shims be
// swapped out is what turns a node under pressure into one that has decided to
// evict but cannot carry it out.
func ContainerdMemoryMi() int64 {
	return containerdMemoryMi
}
