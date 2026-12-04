package hostruntime

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio"
)

func object(id int, kind string, props map[string]any) graphObject {
	result := graphObject{ID: id, Type: kind}
	result.Info.Props = props
	return result
}

func testGraph() graph {
	return graph{
		0: object(0, coreType, nil),
		5: object(5, clientType, map[string]any{"pipewire.sec.pid": "99", "pipewire.sec.uid": "1000"}),
		6: object(6, clientType, map[string]any{"pipewire.sec.pid": "99", "pipewire.sec.uid": "1000"}),
		7: object(7, clientType, map[string]any{"pipewire.sec.pid": "230", "pipewire.sec.uid": "1000"}),
		8: object(8, deviceType, map[string]any{
			"device.api": "bluez5", "client.id": "5", "object.serial": "80",
			"api.bluez5.path":    "/org/bluez/hci0/dev_00_11_22_33_44_55",
			"api.bluez5.address": "00:11:22:33:44:55",
		}),
		9: object(9, nodeType, map[string]any{
			"media.class": "Audio/Sink", "device.id": "8", "client.id": "5", "object.serial": "90",
		}),
		10: object(10, nodeType, map[string]any{
			"media.class": "Audio/Source", "device.id": "8", "client.id": "6", "object.serial": "100",
			"bluez5.loopback": true,
		}),
		11: object(11, portType, map[string]any{"node.id": "9", "port.direction": "in", "object.serial": "110"}),
		12: object(12, portType, map[string]any{"node.id": "9", "port.direction": "out", "object.serial": "120"}),
		13: object(13, nodeType, map[string]any{
			"media.class": "Audio/Source", "device.id": "8", "client.id": "7", "object.serial": "130",
			"api.bluez5.path": "/org/bluez/hci0/dev_00_11_22_33_44_55",
		}),
		14: object(14, nodeType, map[string]any{"media.class": "Audio/Source", "device.api": "alsa", "object.serial": "140"}),
	}
}

func TestVerifiedScopesRejectFallbackAndMonitorPorts(t *testing.T) {
	system := testGraph()
	inventory := system.inventory("node-a", nil, time.Now())
	if len(inventory.report.Capture) != 1 || len(inventory.report.Playback) != 1 {
		t.Fatalf("unexpected advertised device directions: %+v", inventory.report)
	}
	scope, err := inventory.scope(bluetoothaudio.Grant{
		ApplicationUID: "uid", Workload: "demo", Container: "app", Node: "node-a",
		Access: []bluetoothaudio.Access{{Type: bluetoothaudio.Playback, Ref: inventory.report.Playback[0].ResourceName}},
	})
	if err != nil {
		t.Fatal(err)
	}
	limited := graph{0: system[0], 8: system[8], 9: system[9], 11: system[11]}
	limited[15] = object(15, clientType, map[string]any{
		"pipewire.sec.engine": accessEngine, "pipewire.sec.instance-id": "g-" + scope.id,
		"pipewire.access.effective": accessEngine, "pipewire.access": "restricted",
	})
	if err := scope.verify(limited, system); err != nil {
		t.Fatalf("rejecting valid playback graph: %v", err)
	}

	for _, unexpected := range []int{10, 12, 13, 14} {
		limited[unexpected] = system[unexpected]
		if err := scope.verify(limited, system); err == nil {
			t.Errorf("unsafe object %d was allowed", unexpected)
		}
		delete(limited, unexpected)
	}
	delete(limited, 15)
	if err := scope.verify(limited, system); err == nil || !strings.Contains(err.Error(), "permission hook") {
		t.Fatalf("graph without the policy marker was accepted: %v", err)
	}
}

func TestCaptureAllowsOnlyTrustedDeviceOwnedLoopback(t *testing.T) {
	system := testGraph()
	scope := scope{allowed: map[string]struct{}{"r/org/bluez/hci0/dev_00_11_22_33_44_55": {}}}
	if !scope.permittedNode(system, system[10]) || scope.permittedNode(system, system[13]) {
		t.Fatal("lookalike source accepted or real WirePlumber loopback rejected")
	}
	internal := system[10]
	internal.Info.Props["api.bluez5.internal"] = true
	if scope.permittedNode(system, internal) {
		t.Fatal("physical backend hidden by WirePlumber should not be exposed")
	}
}

func TestInventoryFollowsStableAdapterResource(t *testing.T) {
	system := testGraph()
	first := system.inventory("node-a", map[string]string{"hci0": "stable-adapter"}, time.Now())
	device := system[8]
	device.Info.Props["api.bluez5.path"] = "/org/bluez/hci4/dev_00_11_22_33_44_55"
	second := system.inventory("node-a", map[string]string{"hci4": "stable-adapter"}, time.Now())
	if first.report.Capture[0].ResourceName != second.report.Capture[0].ResourceName ||
		second.report.Capture[0].Adapter != "hci4" {
		t.Fatalf("adapter renumbering changed persisted identity: %+v %+v", first.report, second.report)
	}
}

func TestInactiveBluetoothProfileDirections(t *testing.T) {
	capture, playback := profileDirections(json.RawMessage(
		`[["Audio/Source", 1, "card.profile.devices", [0]], ["Audio/Sink", 1, "card.profile.devices", [1]]]`))
	if !capture || !playback {
		t.Fatal("BlueZ duplex profile should advertise each direction before switching profile")
	}
}
