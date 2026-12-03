package main

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
)

func TestModuleKeySeparatesDirectionAndResource(t *testing.T) {
	capture := moduleKey(audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "capture"})
	playback := moduleKey(audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "playback"})
	other := moduleKey(audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-b", Direction: "capture"})
	if capture == playback || capture == other || playback == other {
		t.Fatalf("module keys collide: %q %q %q", capture, playback, other)
	}
}
