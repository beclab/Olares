package audiobroker

import (
	"context"
	"io"
	"testing"
)

type staticAuthorizationFetcher struct {
	authorization BluetoothAudioAuthorizationsResponse
}

func (f staticAuthorizationFetcher) Fetch(context.Context, string) (BluetoothAudioAuthorizationsResponse, error) {
	return f.authorization, nil
}

type recordingStreamer struct {
	captureTarget  string
	playbackTarget string
}

func (s *recordingStreamer) Capture(_ context.Context, target string, _ io.Writer) error {
	s.captureTarget = target
	return nil
}

func (s *recordingStreamer) Playback(_ context.Context, target string, _ io.Reader) error {
	s.playbackTarget = target
	return nil
}

func TestEndpointTargetRequiresMatchingAuthorizedDevice(t *testing.T) {
	capability := BluetoothAudioCapabilityAuthorization{Adapter: "hci0", Address: "80:E4:02:15:90:D0", Direction: "capture"}
	endpoints := []Endpoint{
		{Adapter: "hci1", Address: capability.Address, Online: true, Selectable: true, CaptureTargets: []string{"wrong-adapter"}},
		{Adapter: "hci0", Address: "00:00:00:00:00:01", Online: true, Selectable: true, CaptureTargets: []string{"wrong-device"}},
		{Adapter: "hci0", Address: capability.Address, Online: true, Selectable: true, CaptureTargets: []string{"authorized-source"}},
	}
	if target := endpointTarget(endpoints, capability, "capture"); target != "authorized-source" {
		t.Fatalf("target=%q", target)
	}
}

func TestAuthorizedCapabilityRequiresRefAndDirection(t *testing.T) {
	capabilities := []BluetoothAudioCapabilityAuthorization{{Ref: "audio-a", Direction: "capture"}}
	if _, ok := authorizedCapability(capabilities, "audio-a", "playback"); ok {
		t.Fatal("capture authorization allowed playback")
	}
	if _, ok := authorizedCapability(capabilities, "audio-b", "capture"); ok {
		t.Fatal("authorization leaked to another device")
	}
}
