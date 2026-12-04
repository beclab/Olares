package compute

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"github.com/beclab/api/manifest"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestManualInstallJointCapacity(t *testing.T) {
	for _, tc := range []struct {
		name, shareMode string
		cardGiB         []int
		a, b            string
		wantBlocked     bool
	}{
		{"one exclusive card", "0", []int{24}, "8Gi", "8Gi", true},
		{"two occupied exclusive cards", "0", []int{24, 24}, "8Gi", "8Gi", false},
		{"leave large exclusive card for second consumer", "0", []int{24, 8}, "8Gi", "24Gi", false},
		{"slices exactly fill occupied card", "1", []int{24}, "8Gi", "16Gi", false},
		{"slices exceed empty-card capacity", "1", []int{24}, "12Gi", "13Gi", true},
		{"time slices share whole card", "2", []int{24}, "24Gi", "24Gi", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := hamiNode("gpu", "", true)
			node.Annotations[constants.NodeNvidiaRegistryKey] = ""
			var occupied []Allocation
			for i, size := range tc.cardGiB {
				id := fmt.Sprintf("GPU-%d", i)
				node.Annotations[constants.NodeNvidiaRegistryKey] += hamiRegisterAnnotation(id, size*1024, true)
				node.Annotations[shareModeAnnotationKey(id)] = tc.shareMode
				binding := Allocation{AppName: "other", Owner: "bob", Mode: utils.NvidiaCardType, NodeName: node.Name, DeviceID: id}
				if tc.shareMode == "1" {
					binding.Memory = int64(size) * gi
				}
				occupied = append(occupied, binding)
			}
			data, err := json.Marshal(occupied)
			if err != nil {
				t.Fatal(err)
			}
			cm := &corev1.ConfigMap{}
			cm.Namespace, cm.Name = allocationConfigMapNamespace, allocationConfigMapName
			cm.Data = map[string]string{allocationConfigMapKey: string(data)}
			client := fake.NewClientBuilder().WithObjects(node, cm).Build()

			app := &appcfg.ApplicationConfig{AppName: "models", OwnerName: "alice", WorkloadOptions: appcfg.WorkloadOptions{}}
			replicas := int32(1)
			for name, minimum := range map[string]string{"a": tc.a, "b": tc.b} {
				mode := appcfg.ResourceMode{Mode: utils.NvidiaCardType, SupportMultiCards: true,
					ResourceRequirement: appcfg.ResourceRequirement{RequiredGPU: minimum}}
				app.WorkloadOptions[name] = manifest.WorkloadOption{
					Replicas:    &replicas,
					Accelerator: &manifest.WorkloadAccelerator{PerPod: appcfg.PerPodAll, Modes: []appcfg.ResourceMode{mode}},
				}
			}
			ok, err := AppInstallable(t.Context(), client, app)
			if tc.wantBlocked {
				var failure *consumerPlacementError
				if ok || !errors.As(err, &failure) || failure.consumer != "b" {
					t.Fatalf("expected b to be unplaceable, got installable=%t err=%v", ok, err)
				}
			} else if !ok || err != nil {
				t.Fatalf("should install and wait for manual selection: %v", err)
			}
			after, err := loadAllocations(t.Context(), client)
			if err != nil || !slices.Equal(after, occupied) {
				t.Fatalf("capacity check changed allocations: got %+v, err=%v", after, err)
			}
		})
	}
}

func TestManualInstallSplitTopology(t *testing.T) {
	app := &appcfg.ApplicationConfig{AppName: "split"}
	req := consumerReq("model", appcfg.PerPodSplit, 2, 16*gi)
	first, second := exclusiveCard("first"), exclusiveCard("second")
	first.SupportType, first.Memory = SupportTypeMemorySlice, 12*gi
	second.SupportType, second.Memory = SupportTypeMemorySlice, 4*gi
	nodes := []Node{nvidiaNode("a", first), nvidiaNode("b", second)}
	req.SupportMultiNodes = false
	if err := checkManualInstallCapacity(t.Context(), app, []Requirement{req}, nodes); !errors.Is(err, ErrConsumerUnplaceable) {
		t.Fatalf("two replicas on separate nodes should require multi-node support: %v", err)
	}
	req.SupportMultiNodes = true
	if err := checkManualInstallCapacity(t.Context(), app, []Requirement{req}, nodes); err != nil {
		t.Fatalf("each replica can use one card; the two quotas cover 16 GiB: %v", err)
	}
}

func TestJointMemorySlicesCanBeRedistributed(t *testing.T) {
	// The first consumer needs both cards. To fit the second consumer its
	// initial 8+4 GiB shares can move to 4+8 GiB.
	card := Device{Mode: utils.NvidiaCardType, SupportType: SupportTypeMemorySlice, Memory: 8 * gi}
	search := installCapacitySearch{
		cards: []resolvedSelection{{device: card}, {device: card}},
		reqs:  []Requirement{consumerReq("first", appcfg.PerPodAll, 1, 12*gi), consumerReq("second", appcfg.PerPodOne, 1, 4*gi)},
	}
	sets := [][]int{{0, 1}, {0}}
	if !search.quotasFit(sets) {
		t.Fatal("valid quota redistribution rejected")
	}
	search.reqs[1].RequiredGPU++
	if search.quotasFit(sets) {
		t.Fatal("oversubscribed slices accepted")
	}
}
