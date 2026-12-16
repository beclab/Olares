package audiobroker

import "testing"

func TestPulseAudioEndpointsWinsWithCoexistingPipeWireCore(t *testing.T) {
	adapters := BlueZAdapters("/org/bluez/hci0/dev_80_E4_02_15_90_D0")
	cards := []byte(`[{"name":"bluez_card.80_E4_02_15_90_D0","properties":{"device.bus":"bluetooth","device.string":"80:E4:02:15:90:D0","device.description":"Headset"},"profiles":{"headset_head_unit":{"sinks":1,"sources":1,"available":true},"a2dp_sink":{"sinks":1,"sources":0,"available":true}}}]`)
	sources := []byte(`[{"name":"bluez_source.80_E4_02_15_90_D0.headset_head_unit","properties":{"device.string":"80:E4:02:15:90:D0"}}]`)
	endpoints, err := PulseAudioEndpoints(cards, sources, []byte(`[]`), adapters)
	if err != nil || len(endpoints) != 1 {
		t.Fatalf("endpoints=%#v err=%v", endpoints, err)
	}
	endpoint := endpoints[0]
	if endpoint.Backend != "pulseaudio" || endpoint.SessionManager != "pulseaudio" || endpoint.Adapter != "hci0" || !endpoint.Selectable || len(endpoint.Directions) != 2 {
		t.Fatalf("endpoint=%#v", endpoint)
	}
	// An unrelated PipeWire core with no bluez5 objects must not mask the
	// native PulseAudio Bluetooth endpoint.
	pipewire, err := PipeWireEndpoints([]byte(`[{"id":0,"type":"PipeWire:Interface:Core","info":{"props":{"core.name":"pipewire-0"}}}]`), adapters, false)
	if err != nil || len(pipewire) != 0 || SelectEndpoints(pipewire, endpoints)[0].Backend != "pulseaudio" {
		t.Fatalf("pipewire=%#v selected=%#v err=%v", pipewire, SelectEndpoints(pipewire, endpoints), err)
	}
}

func TestPipeWireEndpointsRequireWirePlumber(t *testing.T) {
	adapters := BlueZAdapters("/org/bluez/hci1/dev_80_E4_02_15_90_D0")
	dump := []byte(`[{"id":41,"type":"PipeWire:Interface:Node","info":{"props":{"device.api":"bluez5","api.bluez5.address":"80:E4:02:15:90:D0","media.class":"Audio/Source","node.name":"bluez_input.80_E4_02_15_90_D0","api.bluez5.profile":"headset-head-unit"}}}]`)
	unsupported, err := PipeWireEndpoints(dump, adapters, false)
	if err != nil || len(unsupported) != 1 || unsupported[0].Selectable || unsupported[0].Reason != "unsupportedSessionManager" {
		t.Fatalf("unsupported=%#v err=%v", unsupported, err)
	}
	supported, err := PipeWireEndpoints(dump, adapters, true)
	if err != nil || len(supported) != 1 || !supported[0].Selectable || supported[0].SessionManager != "wireplumber" {
		t.Fatalf("supported=%#v err=%v", supported, err)
	}
}

func TestSelectablePulseAudioEndpointWinsOverUnsupportedPipeWireEndpoint(t *testing.T) {
	pulse := Endpoint{ID: "pulse:headset", Adapter: "hci0", Address: "80:E4:02:15:90:D0", Backend: "pulseaudio", Selectable: true}
	pipewire := Endpoint{ID: "pipewire:headset", Adapter: "hci0", Address: "80:E4:02:15:90:D0", Backend: "pipewire", Selectable: false, Reason: "unsupportedSessionManager"}

	selected := SelectEndpoints([]Endpoint{pipewire}, []Endpoint{pulse})
	if len(selected) != 1 || selected[0].Backend != "pulseaudio" || !selected[0].Selectable {
		t.Fatalf("selected=%#v", selected)
	}
}

func TestAttachPulseTargetsKeepsBackendNamesInternal(t *testing.T) {
	endpoints := []Endpoint{{Adapter: "hci0", Address: "80:E4:02:15:90:D0"}}
	result, err := AttachPulseTargets(endpoints, nil,
		[]byte(`[{"name":"bluez_source.80_E4_02_15_90_D0.headset","properties":{"device.string":"80:E4:02:15:90:D0"}}]`),
		[]byte(`[{"name":"bluez_sink.80_E4_02_15_90_D0.a2dp","properties":{"device.string":"80:E4:02:15:90:D0"}}]`))
	if err != nil || len(result[0].CaptureTargets) != 1 || len(result[0].PlaybackTargets) != 1 {
		t.Fatalf("targets=%#v err=%v", result, err)
	}
}

func TestPulseAudioEndpointsExcludesSinkMonitorFromCapture(t *testing.T) {
	cards := []byte(`[{"name":"bluez_card.88_15_C5_4E_A8_72","properties":{"device.bus":"bluetooth","device.string":"88:15:C5:4E:A8:72"},"profiles":{"handsfree_head_unit":{"sinks":1,"sources":1,"available":true}}}]`)
	sources := []byte(`[
		{"name":"bluez_sink.88_15_C5_4E_A8_72.handsfree_head_unit.monitor","properties":{"device.string":"88:15:C5:4E:A8:72","device.class":"monitor"}},
		{"name":"bluez_source.88_15_C5_4E_A8_72.handsfree_head_unit","properties":{"device.string":"88:15:C5:4E:A8:72","device.class":"sound"}}
	]`)
	endpoints, err := PulseAudioEndpoints(cards, sources, []byte(`[]`), map[string]string{"88:15:C5:4E:A8:72": "hci0"})
	if err != nil {
		t.Fatal(err)
	}
	if len(endpoints) != 1 {
		t.Fatalf("expected one endpoint, got %#v", endpoints)
	}
	want := "bluez_source.88_15_C5_4E_A8_72.handsfree_head_unit"
	if len(endpoints[0].CaptureTargets) != 1 || endpoints[0].CaptureTargets[0] != want {
		t.Fatalf("capture targets = %#v, want [%q]", endpoints[0].CaptureTargets, want)
	}
}

func TestPulseAudioEndpointsTargetActiveProfileOnly(t *testing.T) {
	cards := []byte(`[{"name":"bluez_card.80_E4_02_15_90_D0","active_profile":"headset_head_unit","properties":{"device.bus":"bluetooth","device.string":"80:E4:02:15:90:D0"},"profiles":{"headset_head_unit":{"sinks":1,"sources":1,"available":true},"a2dp_sink":{"sinks":1,"sources":0,"available":true}}}]`)
	// The A2DP sink of the previous profile is still listed and sorts first.
	sinks := []byte(`[
		{"name":"bluez_sink.80_E4_02_15_90_D0.a2dp_sink","properties":{"device.string":"80:E4:02:15:90:D0","bluetooth.protocol":"a2dp_sink"}},
		{"name":"bluez_sink.80_E4_02_15_90_D0.headset_head_unit","properties":{"device.string":"80:E4:02:15:90:D0","bluetooth.protocol":"headset_head_unit"}}
	]`)
	endpoints, err := PulseAudioEndpoints(cards, []byte(`[]`), sinks, map[string]string{"80:E4:02:15:90:D0": "hci0"})
	if err != nil || len(endpoints) != 1 {
		t.Fatalf("endpoints=%#v err=%v", endpoints, err)
	}
	want := []string{"bluez_sink.80_E4_02_15_90_D0.headset_head_unit"}
	if got := endpoints[0].PlaybackTargets; len(got) != 1 || got[0] != want[0] {
		t.Fatalf("playback targets = %#v, want %#v", got, want)
	}
}

func TestAttachPulseTargetsUsesActiveProfileOfPipeWireCard(t *testing.T) {
	endpoints := []Endpoint{{Adapter: "hci0", Address: "80:E4:02:15:90:D0"}}
	// PipeWire numbers its nodes, so only api.bluez5.profile identifies the
	// profile, and the card profile carries a codec suffix.
	cards := []byte(`[{"name":"bluez_card.80_E4_02_15_90_D0","active_profile":"a2dp-sink-aac","properties":{"device.string":"80:E4:02:15:90:D0"}}]`)
	sinks := []byte(`[
		{"name":"bluez_output.80_E4_02_15_90_D0.0","properties":{"api.bluez5.address":"80:E4:02:15:90:D0","api.bluez5.profile":"headset-head-unit"}},
		{"name":"bluez_output.80_E4_02_15_90_D0.1","properties":{"api.bluez5.address":"80:E4:02:15:90:D0","api.bluez5.profile":"a2dp-sink"}},
		{"name":"bluez_output.80_E4_02_15_90_D0.2","properties":{"api.bluez5.address":"80:E4:02:15:90:D0"}}
	]`)
	sources := []byte(`[{"name":"bluez_input.80_E4_02_15_90_D0.0","properties":{"api.bluez5.address":"80:E4:02:15:90:D0","api.bluez5.profile":"headset-head-unit"}}]`)
	result, err := AttachPulseTargets(endpoints, cards, sources, sinks)
	if err != nil {
		t.Fatal(err)
	}
	// The node without profile information is kept; only nodes known to belong
	// to another profile are dropped.
	wantPlayback := []string{"bluez_output.80_E4_02_15_90_D0.1", "bluez_output.80_E4_02_15_90_D0.2"}
	if got := result[0].PlaybackTargets; len(got) != 2 || got[0] != wantPlayback[0] || got[1] != wantPlayback[1] {
		t.Fatalf("playback targets = %#v, want %#v", got, wantPlayback)
	}
	if got := result[0].CaptureTargets; len(got) != 0 {
		t.Fatalf("capture targets = %#v, want none under A2DP", got)
	}
}

func TestPulseProfileMatches(t *testing.T) {
	for _, tc := range []struct {
		node, active string
		want         bool
	}{
		{"a2dp_sink", "a2dp_sink", true},
		{"a2dp_sink", "a2dp_sink_aac", true},
		{"a2dp-sink", "a2dp-sink-sbc_xq", true},
		{"headset_head_unit", "headset-head-unit", true},
		{"", "a2dp_sink", true},
		{"headset_head_unit", "a2dp_sink", false},
		{"handsfree_head_unit", "headset_head_unit", false},
		{"a2dp_sink", "a2dp_sink2", false},
	} {
		if got := pulseProfileMatches(tc.node, tc.active); got != tc.want {
			t.Errorf("pulseProfileMatches(%q, %q) = %v, want %v", tc.node, tc.active, got, tc.want)
		}
	}
}

func TestPulseProfileForDirectionPrefersHeadsetForCaptureAndA2DPForPlayback(t *testing.T) {
	cards := []byte(`[{"name":"bluez_card.88_15_C5_4E_A8_72","properties":{"device.string":"88:15:C5:4E:A8:72"},"profiles":{"a2dp_sink":{"sinks":1,"sources":0,"available":true},"handsfree_head_unit":{"sinks":1,"sources":1,"available":true}}}]`)
	card, profile, err := PulseProfileForDirection(cards, "88:15:C5:4E:A8:72", "capture")
	if err != nil || card != "bluez_card.88_15_C5_4E_A8_72" || profile != "handsfree_head_unit" {
		t.Fatalf("capture card=%q profile=%q err=%v", card, profile, err)
	}
	_, profile, err = PulseProfileForDirection(cards, "88:15:C5:4E:A8:72", "playback")
	if err != nil || profile != "a2dp_sink" {
		t.Fatalf("playback profile=%q err=%v", profile, err)
	}
}

func TestPulseProfileForDirectionRejectsUnavailableCapture(t *testing.T) {
	cards := []byte(`[{"name":"bluez_card.88_15_C5_4E_A8_72","properties":{"device.string":"88:15:C5:4E:A8:72"},"profiles":{"a2dp_sink":{"sinks":1,"sources":0,"available":true},"handsfree_head_unit":{"sinks":1,"sources":1,"available":false}}}]`)
	if _, _, err := PulseProfileForDirection(cards, "88:15:C5:4E:A8:72", "capture"); err == nil {
		t.Fatal("unavailable capture profile was selected")
	}
}
