package apiserver

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/manifest"
)

func int32Ptr(value int32) *int32 { return &value }

func attachmentTestConfig() *appcfg.ApplicationConfig {
	return &appcfg.ApplicationConfig{
		AppName: "demo",
		WorkloadOptions: appcfg.WorkloadOptions{
			"server": {
				Replicas: int32Ptr(1),
				Allow: []appcfg.WorkloadCapability{
					{Type: "folder", Containers: []string{"server"}},
					{Type: "device.video", Containers: []string{"server"}},
					{Type: "device.bluetooth", Containers: []string{"server"}},
				},
			},
		},
	}
}

func TestAttachmentCapabilitiesResponse(t *testing.T) {
	zero := int32(0)
	cfg := attachmentTestConfig()
	cfg.WorkloadOptions["background"] = appcfg.WorkloadOption{Replicas: &zero}

	got := attachmentCapabilitiesResponse(cfg)
	if len(got.Workloads) != 2 {
		t.Fatalf("workloads=%#v", got.Workloads)
	}
	if got.Workloads[0].Name != "background" || got.Workloads[0].Replicas == nil || *got.Workloads[0].Replicas != 0 {
		t.Fatalf("first workload=%#v", got.Workloads[0])
	}
	server := got.Workloads[1]
	if server.Name != "server" || server.Replicas == nil || *server.Replicas != 1 {
		t.Fatalf("server workload=%#v", server)
	}
	if len(server.Capabilities) != 3 || server.Capabilities[0].Type != "folder" || server.Capabilities[1].Type != "device.video" || server.Capabilities[2].Type != "device.bluetooth" {
		t.Fatalf("server capabilities=%#v", server.Capabilities)
	}
	if len(server.Capabilities[0].Containers) != 1 || server.Capabilities[0].Containers[0] != "server" {
		t.Fatalf("folder containers=%#v", server.Capabilities[0].Containers)
	}
}

func TestAttachmentCapabilitiesResponseGPURequirement(t *testing.T) {
	gpu := appcfg.ResourceMode{Mode: "nvidia"}
	cpu := appcfg.ResourceMode{Mode: "cpu"}
	cases := []struct {
		name     string
		modes    []appcfg.ResourceMode
		selected string
		wantGPU  bool
	}{
		{name: "single GPU mode", modes: []appcfg.ResourceMode{gpu}, wantGPU: true},
		{name: "selected GPU mode", modes: []appcfg.ResourceMode{cpu, gpu}, selected: gpu.Mode, wantGPU: true},
		{name: "selected CPU mode", modes: []appcfg.ResourceMode{cpu, gpu}, selected: cpu.Mode},
		{name: "ambiguous mode", modes: []appcfg.ResourceMode{cpu, gpu}},
		{name: "unknown mode", modes: []appcfg.ResourceMode{gpu}, selected: "unknown"},
		{name: "empty mode", modes: []appcfg.ResourceMode{{}}},
		{name: "no accelerator declaration"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			cfg := attachmentTestConfig()
			worker := appcfg.WorkloadOption{Replicas: int32Ptr(0)}
			if tt.modes != nil {
				worker.Accelerator = &manifest.WorkloadAccelerator{Modes: tt.modes}
			}
			cfg.WorkloadOptions["worker"] = worker
			cfg.SelectedGpuTypes = map[string]string{"worker": tt.selected}

			response, err := json.Marshal(attachmentCapabilitiesResponse(cfg))
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Workloads []struct {
					Name        string `json:"name"`
					RequiresGPU *bool  `json:"requiresGpu"`
				} `json:"workloads"`
			}
			if err := json.Unmarshal(response, &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Workloads) != 2 || result.Workloads[1].Name != "worker" {
				t.Fatalf("unexpected workloads in %s", response)
			}
			if result.Workloads[0].RequiresGPU != nil {
				t.Fatalf("unrelated server workload has requiresGpu in %s", response)
			}
			got := result.Workloads[1].RequiresGPU
			if tt.wantGPU && (got == nil || !*got) || !tt.wantGPU && got != nil {
				t.Fatalf("requiresGpu should be true or omitted (want true: %v), got %s", tt.wantGPU, response)
			}
		})
	}
}

func TestValidateBluetoothAttachment(t *testing.T) {
	cfg := attachmentTestConfig()
	inventory := []DeviceInventoryItem{{
		Node: "node-a", Type: "device.bluetooth", ResourceName: "devices.bytetrade.io/bluetooth-p-1",
		Adapter: "hci1", Address: "00:1A:7D:DA:71:13", AccessMode: "shared", Online: true, Selectable: true,
	}}
	attachment := appv1alpha1.Attachment{
		Workload: "server", Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a",
	}
	if err := validateAttachments([]appv1alpha1.Attachment{attachment}, nil, cfg, inventory); err != nil {
		t.Fatalf("valid Bluetooth attachment rejected: %v", err)
	}
}

func TestBluetoothInventoryJSONAndSharedReservation(t *testing.T) {
	raw := `{"schemaVersion":1,"bluetooth":[{"uid":"p-1","resourceName":"devices.bytetrade.io/bluetooth-p-1","online":true,"selectable":true,"adapter":"hci1","address":"00:1A:7D:DA:71:13","accessMode":"shared"}]}`
	var inventory nodeDeviceInventory
	if err := json.Unmarshal([]byte(raw), &inventory); err != nil {
		t.Fatal(err)
	}
	if len(inventory.Bluetooth) != 1 {
		t.Fatalf("Bluetooth inventory=%#v", inventory.Bluetooth)
	}
	item := inventory.Bluetooth[0]
	item.Node = "node-a"
	item.Type = "device.bluetooth"
	reserved := map[string]string{"node-a/device.bluetooth/devices.bytetrade.io/bluetooth-p-1": "other-app"}
	applyDeviceReservation(&item, reserved)
	if !item.Selectable || item.Reason != "" {
		t.Fatalf("shared Bluetooth adapter was reserved exclusively: %#v", item)
	}

	item.AccessMode = ""
	applyDeviceReservation(&item, reserved)
	if item.Selectable || item.Reason == "" {
		t.Fatalf("exclusive device reservation was not applied: %#v", item)
	}
}

func TestValidateAttachments(t *testing.T) {
	cfg := attachmentTestConfig()
	inventory := []DeviceInventoryItem{{
		Node: "node-a", Type: "device.video", ResourceName: "devices.bytetrade.io/video-camera", Online: true, Selectable: true,
	}}
	next := []appv1alpha1.Attachment{
		{Workload: "server", Type: "folder", Ref: "drive/Home/photos", Name: "photos"},
		{Workload: "server", Type: "device.video", Ref: "devices.bytetrade.io/video-camera", Node: "node-a"},
	}
	if err := validateAttachments(next, nil, cfg, inventory); err != nil {
		t.Fatalf("valid attachments rejected: %v", err)
	}
}

func TestValidateAttachmentsAllowsExistingOfflineDevice(t *testing.T) {
	cfg := attachmentTestConfig()
	attachment := appv1alpha1.Attachment{Workload: "server", Type: "device.video", Ref: "devices.bytetrade.io/video-camera", Node: "node-a"}
	if err := validateAttachments([]appv1alpha1.Attachment{attachment}, []appv1alpha1.Attachment{attachment}, cfg, nil); err != nil {
		t.Fatalf("existing offline attachment rejected: %v", err)
	}
}

func TestValidateAttachmentsRejectsUnsafeFolderAndNewOfflineDevice(t *testing.T) {
	cfg := attachmentTestConfig()
	tests := []appv1alpha1.Attachment{
		{Workload: "server", Type: "folder", Ref: "drive/Home/%2e%2e/secrets", Name: "secrets"},
		{Workload: "server", Type: "device.video", Ref: "devices.bytetrade.io/video-missing", Node: "node-a"},
	}
	for _, attachment := range tests {
		if err := validateAttachments([]appv1alpha1.Attachment{attachment}, nil, cfg, nil); err == nil {
			t.Fatalf("invalid attachment accepted: %#v", attachment)
		}
	}
}

func TestValidateAttachmentsExternalFolderRequiresMatchingNode(t *testing.T) {
	cfg := attachmentTestConfig()
	tests := []appv1alpha1.Attachment{
		{Workload: "server", Type: "folder", Ref: "external/node-a/usb/photos", Name: "photos"},
		{Workload: "server", Type: "folder", Ref: "external/node-a/usb/photos", Name: "photos", Node: "node-b"},
	}
	for _, attachment := range tests {
		if err := validateAttachments([]appv1alpha1.Attachment{attachment}, nil, cfg, nil); err == nil {
			t.Fatalf("external folder with invalid node accepted: %#v", attachment)
		}
	}
	valid := appv1alpha1.Attachment{Workload: "server", Type: "folder", Ref: "external/node-a/usb/photos", Name: "photos", Node: "node-a"}
	if err := validateAttachments([]appv1alpha1.Attachment{valid}, nil, cfg, nil); err != nil {
		t.Fatalf("valid external folder rejected: %v", err)
	}
}

func TestValidateAttachmentsRejectsFolderDeviceNodeConflict(t *testing.T) {
	cfg := attachmentTestConfig()
	inventory := []DeviceInventoryItem{{
		Node: "node-b", Type: "device.video", ResourceName: "devices.bytetrade.io/video-camera", Online: true, Selectable: true,
	}}
	attachments := []appv1alpha1.Attachment{
		{Workload: "server", Type: "folder", Ref: "external/node-a/usb/photos", Name: "photos", Node: "node-a"},
		{Workload: "server", Type: "device.video", Ref: "devices.bytetrade.io/video-camera", Node: "node-b"},
	}
	if err := validateAttachments(attachments, nil, cfg, inventory); err == nil {
		t.Fatal("folder/device node conflict was accepted")
	}
}

func TestAffectedWorkloadsSortedAndDeduplicated(t *testing.T) {
	old := []appv1alpha1.Attachment{{Workload: "z"}, {Workload: "a"}}
	next := []appv1alpha1.Attachment{{Workload: "a"}, {Workload: "m"}}
	got := affectedWorkloads(old, next)
	want := []string{"a", "m", "z"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("affectedWorkloads=%v, want %v", got, want)
		}
	}
}

func TestBluetoothAudioCapabilitiesAndInventory(t *testing.T) {
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"audio":   {Allow: []appcfg.WorkloadCapability{{Type: "device.audio", Containers: []string{"app"}}}},
		"adapter": {Allow: []appcfg.WorkloadCapability{{Type: "device.bluetooth", Containers: []string{"app"}}}},
	}}
	allowed, err := deviceTypesForWorkload(cfg, "audio")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := allowed[bluetoothaudio.Capture]; !ok {
		t.Fatal("audio receiver is missing Bluetooth capture")
	}
	if _, ok := allowed[bluetoothaudio.Playback]; !ok {
		t.Fatal("audio receiver is missing Bluetooth playback")
	}
	adapter, err := deviceTypesForWorkload(cfg, "adapter")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	raw := `{"schemaVersion":1,"reportedAt":"2026-12-04T08:00:00Z","capture":[{"resourceName":"headset-one","online":true,"selectable":true}]}`
	if items := appendBluetoothAudioInventory(nil, "node-one", raw, adapter, now); len(items) != 0 {
		t.Fatalf("adapter declaration made audio visible: %#v", items)
	}
	items := appendBluetoothAudioInventory(nil, "node-one", raw, allowed, now)
	if len(items) != 1 || items[0].Type != bluetoothaudio.Capture || !items[0].Selectable {
		t.Fatalf("unexpected Bluetooth audio inventory: %#v", items)
	}
	binding := appv1alpha1.Attachment{Workload: "audio", Node: "node-one", Type: bluetoothaudio.Capture, Ref: "headset-one"}
	if err := validateAttachments([]appv1alpha1.Attachment{binding}, nil, cfg, items); err != nil {
		t.Fatalf("selectable Bluetooth endpoint was rejected: %v", err)
	}
	binding.Type = bluetoothaudio.Playback
	if err := validateAttachments([]appv1alpha1.Attachment{binding}, nil, cfg, items); err == nil {
		t.Fatal("capture inventory was accepted for playback")
	}
	items = appendBluetoothAudioInventory(nil, "node-one", raw, allowed, now.Add(time.Minute))
	if len(items) != 1 || items[0].Selectable || items[0].Online {
		t.Fatalf("stale provider remained selectable: %#v", items)
	}
}
