package compute

import (
	"github.com/beclab/Olares/framework/app-service/pkg/nodememory"
	"math"
	"reflect"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/prometheus"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
)

func TestSimulatePreflightSingleDemand(t *testing.T) {
	report, err := SimulatePreflight([]PreflightDemand{cpuDemand("app", "alice", 100)}, installablePreflightSnapshot())
	if err != nil {
		t.Fatalf("simulate: %v", err)
	}
	if !report.Installable || report.FailedDemandID != "" || report.Reason != "" || len(report.Pressure) != 0 {
		t.Fatalf("unexpected report: %#v", report)
	}
}

func TestSimulatePreflightAccumulatesInInputOrder(t *testing.T) {
	snapshot := installablePreflightSnapshot()
	snapshot.Pressure.UsageByNode["cpu-a"] = prometheus.NodeResourceUsage{CPUCapacity: 1000}
	b := cpuDemand("b", "alice", 600)
	a := cpuDemand("a", "alice", 400)

	report, err := SimulatePreflight([]PreflightDemand{b, a}, snapshot)
	if err != nil {
		t.Fatalf("simulate: %v", err)
	}
	if report.Installable || report.FailedDemandID != "a" || report.Reason != PreflightReasonNodePressure {
		t.Fatalf("unexpected report: %#v", report)
	}
}

func TestSimulatePreflightStopsAtFirstFailure(t *testing.T) {
	snapshot := installablePreflightSnapshot()
	snapshot.Owners["alice"] = &prometheus.ClusterMetrics{
		CPU:    prometheus.Value{Total: 1},
		Memory: prometheus.Value{Total: 8 * float64(gi)},
	}

	report, err := SimulatePreflight([]PreflightDemand{
		cpuDemand("first", "alice", 1000),
		cpuDemand("never", "bob", 100000),
	}, snapshot)
	if err != nil {
		t.Fatalf("simulate: %v", err)
	}
	if report.Installable || report.FailedDemandID != "first" || report.Reason != PreflightReasonOwnerQuota {
		t.Fatalf("unexpected report: %#v", report)
	}
}

func TestSimulatePreflightValidatesAllOwnerFactsBeforeSimulation(t *testing.T) {
	snapshot := installablePreflightSnapshot()
	delete(snapshot.Owners, "bob")
	snapshot.Cluster.CPU.Usage = snapshot.Cluster.CPU.Total

	_, err := SimulatePreflight([]PreflightDemand{
		cpuDemand("blocked", "alice", 1),
		cpuDemand("missing-owner", "bob", 1),
	}, snapshot)
	if err == nil {
		t.Fatal("missing facts for any demand must fail before simulation")
	}
}

func TestSimulatePreflightExclusiveGPUCompetition(t *testing.T) {
	snapshot := installablePreflightSnapshot()
	snapshot.Nodes = []Node{nvidiaNode("gpu-a", Device{
		ID: "gpu0", Memory: 16 * gi, Health: deviceHealthYes, SupportType: SupportTypeExclusive,
	})}
	snapshot.Pressure = nodePressure("gpu-a")

	report, err := SimulatePreflight([]PreflightDemand{
		gpuDemand("a", "alice", 8*gi),
		gpuDemand("b", "bob", 8*gi),
	}, snapshot)
	if err != nil {
		t.Fatalf("simulate: %v", err)
	}
	if report.Installable || report.FailedDemandID != "b" || report.Reason != PreflightReasonUnschedulable {
		t.Fatalf("unexpected report: %#v", report)
	}
}

func TestSimulatePreflightTimeSliceHostMemory(t *testing.T) {
	// A 32Gi node with two 16Gi time-slice cards, 0.9 threshold, nothing in
	// use yet: 28.8Gi of headroom.
	newSnapshot := func() PreflightSnapshot {
		snapshot := installablePreflightSnapshot()
		snapshot.Nodes = []Node{nvidiaNode("gpu-a",
			Device{ID: "gpu0", Memory: 16 * gi, Health: deviceHealthYes, SupportType: SupportTypeTimeSlice},
			Device{ID: "gpu1", Memory: 16 * gi, Health: deviceHealthYes, SupportType: SupportTypeTimeSlice},
		)}
		snapshot.Pressure = PressureSnapshot{
			Threshold: 0.9,
			UsageByNode: map[string]prometheus.NodeResourceUsage{
				"gpu-a": {MemoryCapacity: 32 * gi, MemoryAvailable: 32 * gi},
			},
		}
		return snapshot
	}
	newDemand := func(memory int64) PreflightDemand {
		demand := gpuDemand("multi", "alice", 24*gi)
		demand.Requirement.RequiredMemory = memory
		demand.Requirement.LimitedMemory = memory
		demand.Requirement.SupportMultiCards = true
		return demand
	}

	// Only the declared 1Gi counts. Adding both cards' 32Gi on top used to
	// make this unschedulable on a node that can host it fine.
	report, err := SimulatePreflight([]PreflightDemand{newDemand(gi)}, newSnapshot())
	if err != nil {
		t.Fatalf("simulate: %v", err)
	}
	if !report.Installable {
		t.Fatalf("expected the app to fit when only its declared memory is charged: %#v", report)
	}

	// The declared memory alone still has to fit under the threshold.
	report, err = SimulatePreflight([]PreflightDemand{newDemand(30 * gi)}, newSnapshot())
	if err != nil {
		t.Fatalf("simulate: %v", err)
	}
	if report.Installable || report.FailedDemandID != "multi" || report.Reason != PreflightReasonNodePressure {
		t.Fatalf("unexpected report: %#v", report)
	}
	if len(report.Pressure) != 1 || len(report.Pressure[0].Dimensions) != 1 ||
		report.Pressure[0].Dimensions[0].Required != 30*gi {
		t.Fatalf("host memory pressure must report only the declared memory: %#v", report.Pressure)
	}
}

func TestSimulatePreflightResourceChecks(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*PreflightSnapshot, *PreflightDemand)
		reason string
	}{
		{
			name: "physical capacity",
			mutate: func(s *PreflightSnapshot, d *PreflightDemand) {
				d.Requirement.RequiredMemory = 65 * gi
				d.Requirement.LimitedMemory = 65 * gi
			},
			reason: PreflightReasonClusterCapacity,
		},
		{
			name: "cluster pressure",
			mutate: func(s *PreflightSnapshot, d *PreflightDemand) {
				s.Cluster.Memory.Usage = 60 * float64(gi)
				d.Requirement.RequiredMemory = gi
				d.Requirement.LimitedMemory = gi
			},
			reason: PreflightReasonClusterPressure,
		},
		{
			name: "owner quota",
			mutate: func(s *PreflightSnapshot, d *PreflightDemand) {
				s.Owners["alice"] = &prometheus.ClusterMetrics{
					CPU:    prometheus.Value{Total: 1},
					Memory: prometheus.Value{Total: 8 * float64(gi)},
				}
				d.Requirement.RequiredCPU = 1000
			},
			reason: PreflightReasonOwnerQuota,
		},
		{
			name: "k8s strict comparison",
			mutate: func(s *PreflightSnapshot, d *PreflightDemand) {
				s.K8sAvailable.CPU = 100
				d.Requirement.RequiredCPU = 100
			},
			reason: PreflightReasonK8sRequest,
		},
		{
			name: "node pressure",
			mutate: func(s *PreflightSnapshot, d *PreflightDemand) {
				s.Pressure.UsageByNode["cpu-a"] = prometheus.NodeResourceUsage{CPUCapacity: 100}
				d.Requirement.RequiredCPU = 100
			},
			reason: PreflightReasonNodePressure,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := installablePreflightSnapshot()
			demand := cpuDemand("app", "alice", 1)
			tc.mutate(&snapshot, &demand)
			report, err := SimulatePreflight([]PreflightDemand{demand}, snapshot)
			if err != nil {
				t.Fatalf("simulate: %v", err)
			}
			if report.Installable || report.FailedDemandID != "app" || report.Reason != tc.reason ||
				len(report.Pressure) == 0 {
				t.Fatalf("unexpected report: %#v", report)
			}
		})
	}
}

func TestSimulatePreflightChecksPressureOnUndeclaredDimensions(t *testing.T) {
	snapshot := installablePreflightSnapshot()
	snapshot.Cluster.Memory.Usage = 61 * float64(gi)
	demand := cpuDemand("strict", "alice", 1)

	installPressure, err := apputils.EvaluateClusterPressure(
		apputils.ResourceState{CPU: demand.Requirement.RequiredCPU},
		snapshot.Cluster,
		apputils.ResourceDimensions{CPU: true},
	)
	if err != nil {
		t.Fatalf("evaluate install pressure: %v", err)
	}
	if len(installPressure) != 0 {
		t.Fatalf("real install dimensions should skip undeclared memory: %#v", installPressure)
	}

	report, err := SimulatePreflight([]PreflightDemand{demand}, snapshot)
	if err != nil {
		t.Fatalf("simulate: %v", err)
	}
	if report.Installable || report.FailedDemandID != demand.ID || report.Reason != PreflightReasonClusterPressure {
		t.Fatalf("unexpected report: %#v", report)
	}
	if len(report.Pressure) != 1 || len(report.Pressure[0].Dimensions) != 1 ||
		report.Pressure[0].Dimensions[0].Resource != PressureResourceMemory {
		t.Fatalf("expected memory pressure: %#v", report.Pressure)
	}
}

func TestSimulatePreflightRejectsInvalidSnapshotAndOverflow(t *testing.T) {
	tests := []struct {
		name     string
		snapshot PreflightSnapshot
		demand   PreflightDemand
	}{
		{
			name:     "missing cluster metrics",
			snapshot: PreflightSnapshot{},
			demand:   cpuDemand("missing", "alice", 1),
		},
		{
			name: "missing node metrics",
			snapshot: func() PreflightSnapshot {
				s := installablePreflightSnapshot()
				s.Pressure.UsageByNode = nil
				return s
			}(),
			demand: cpuDemand("missing-node", "alice", 1),
		},
		{
			name: "overflow",
			snapshot: func() PreflightSnapshot {
				s := installablePreflightSnapshot()
				s.Pressure.UsageByNode["cpu-a"] = prometheus.NodeResourceUsage{
					CPUCapacity: math.MaxInt64, CPUUtilization: 1,
				}
				return s
			}(),
			demand: cpuDemand("overflow", "alice", 1),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := SimulatePreflight([]PreflightDemand{tc.demand}, tc.snapshot); err == nil {
				t.Fatal("invalid internal state must return an error")
			}
		})
	}
}

func TestSimulatePreflightDoesNotMutateSnapshot(t *testing.T) {
	snapshot := installablePreflightSnapshot()
	snapshot.Nodes = []Node{nvidiaNode("gpu-a", Device{
		ID: "gpu0", Memory: 16 * gi, Health: deviceHealthYes, SupportType: SupportTypeExclusive,
	})}
	snapshot.Pressure = nodePressure("gpu-a")
	before := clonePreflightSnapshot(snapshot)

	if _, err := SimulatePreflight([]PreflightDemand{gpuDemand("app", "alice", 8*gi)}, snapshot); err != nil {
		t.Fatalf("simulate: %v", err)
	}
	if !reflect.DeepEqual(snapshot, before) {
		t.Fatalf("input snapshot was mutated:\nbefore=%#v\nafter=%#v", before, snapshot)
	}
}

func TestPreflightDebitsRequestMemoryOnThePlacedNode(t *testing.T) {
	for _, demand := range []PreflightDemand{cpuDemand("cpu", "alice", 1), gpuDemand("gpu", "alice", gi)} {
		t.Run(demand.ID, func(t *testing.T) {
			snapshot := installablePreflightSnapshot()
			snapshot.Nodes = []Node{computeNode("busy", utils.NvidiaCardType, 8*gi, SupportTypeTimeSlice),
				computeNode("free", utils.NvidiaCardType, 8*gi, SupportTypeTimeSlice)}
			snapshot.Pressure = nodePressure("busy", "free")
			snapshot.RequestMemoryByNode = map[string]int64{"busy": 7 * gi, "free": 8 * gi}
			demand.Requirement.RequiredMemory = 8 * gi
			demand.Requirement.LimitedMemory = 8 * gi
			report, err := SimulatePreflight([]PreflightDemand{demand}, snapshot)
			if err != nil || !report.Installable {
				t.Fatalf("exactly one node can take this request: %+v, %v", report, err)
			}
			second := demand
			second.ID += "-second"
			report, err = SimulatePreflight([]PreflightDemand{demand, second}, snapshot)
			if err != nil || report.Installable || report.FailedDemandID != second.ID || report.Reason != PreflightReasonK8sRequest || len(report.Pressure) == 0 {
				t.Fatalf("only the first request fits: %+v, %v", report, err)
			}
			if snapshot.RequestMemoryByNode["free"] != 8*gi {
				t.Fatalf("source snapshot changed: %v", snapshot.RequestMemoryByNode)
			}
		})
	}
}

func TestGPURequestShortfallIdentifiesNodeWithEnoughPhysicalCapacity(t *testing.T) {
	snapshot := installablePreflightSnapshot()
	small := computeNode("small", utils.NvidiaCardType, 8*gi, SupportTypeMemorySlice)
	small.allocatableMemory = 4 * gi
	large := computeNode("large", utils.NvidiaCardType, 8*gi, SupportTypeTimeSlice)
	snapshot.Nodes = []Node{small, large}
	snapshot.Pressure = nodePressure("small", "large")
	snapshot.RequestMemoryByNode = map[string]int64{"small": 4 * gi, "large": 7 * gi}
	demand := gpuDemand("gpu", "alice", gi)
	demand.Requirement.RequiredMemory = 8 * gi
	report, err := SimulatePreflight([]PreflightDemand{demand}, snapshot)
	if err != nil || report.Reason != PreflightReasonK8sRequest || len(report.Pressure) != 1 || report.Pressure[0].Source != "node/large" {
		t.Fatalf("want the otherwise eligible GPU node in the request rejection: %+v, %v", report, err)
	}
}

func installablePreflightSnapshot() PreflightSnapshot {
	return PreflightSnapshot{
		Nodes:    []Node{computeNode("cpu-a", utils.CPUType, 64*gi, SupportTypeMemorySlice)},
		Pressure: nodePressure("cpu-a"),
		Cluster: &prometheus.ClusterMetrics{
			MemoryAdmissionReserve: new(nodememory.AdmissionReserve),
			CPU:                    prometheus.Value{Total: 64},
			Memory:                 prometheus.Value{Total: 64 * float64(gi)},
			Disk:                   prometheus.Value{Total: 1024 * float64(gi)},
		},
		Owners: map[string]*prometheus.ClusterMetrics{
			"alice": {},
			"bob":   {},
		},
		K8sAvailable: apputils.ResourceState{CPU: 64000, Memory: 64 * gi},
	}
}

func cpuDemand(id, owner string, cpu int64) PreflightDemand {
	return PreflightDemand{
		ID: id, Application: id, Owner: owner,
		Requirement: Requirement{Mode: utils.CPUType, RequiredCPU: cpu},
	}
}

func gpuDemand(id, owner string, gpu int64) PreflightDemand {
	return PreflightDemand{
		ID: id, Application: id, Owner: owner,
		Requirement: Requirement{Mode: utils.NvidiaCardType, RequiredGPU: gpu, LimitedGPU: gpu},
	}
}

func nodePressure(nodeNames ...string) PressureSnapshot {
	usage := make(map[string]prometheus.NodeResourceUsage, len(nodeNames))
	for _, nodeName := range nodeNames {
		usage[nodeName] = prometheus.NodeResourceUsage{
			CPUCapacity: 100000, MemoryCapacity: 128 * gi, MemoryAvailable: 128 * gi,
			DiskCapacity: 128 * gi, DiskAvailable: 128 * gi,
		}
	}
	return PressureSnapshot{Threshold: 0.9, UsageByNode: usage}
}
