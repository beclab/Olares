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
	result, err := AttachPulseTargets(endpoints,
		[]byte(`[{"name":"bluez_source.80_E4_02_15_90_D0.headset","properties":{"device.string":"80:E4:02:15:90:D0"}}]`),
		[]byte(`[{"name":"bluez_sink.80_E4_02_15_90_D0.a2dp","properties":{"device.string":"80:E4:02:15:90:D0"}}]`))
	if err != nil || len(result[0].CaptureTargets) != 1 || len(result[0].PlaybackTargets) != 1 {
		t.Fatalf("targets=%#v err=%v", result, err)
	}
}
