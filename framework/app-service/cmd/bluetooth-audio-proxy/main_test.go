package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
)

func TestStartModuleLetsPulseAudioCreateFIFO(t *testing.T) {
	runtimeDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(runtimeDir, "streams"), 0o700); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	fakePactl := filepath.Join(binDir, "pactl")
	script := `#!/bin/sh
fifo=""
for arg in "$@"; do
	case "$arg" in
		file=*) fifo="${arg#file=}" ;;
	esac
done
if [ -z "$fifo" ]; then
	echo "missing FIFO argument" >&2
	exit 2
fi
if [ -e "$fifo" ]; then
	echo "FIFO was created before PulseAudio loaded the module" >&2
	exit 3
fi
mkfifo "$fifo"
printf '7\n'
`
	if err := os.WriteFile(fakePactl, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := &proxy{config: config{RuntimeDir: runtimeDir}, server: "unix:/tmp/test-pulse.sock"}
	module, err := p.startModule(ctx, audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "capture"})
	if err != nil {
		t.Fatalf("start module: %v", err)
	}
	defer os.Remove(module.fifo)
	if module.index != "7" {
		t.Fatalf("module index=%q", module.index)
	}
	info, err := os.Stat(module.fifo)
	if err != nil {
		t.Fatalf("stat FIFO: %v", err)
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("PulseAudio did not create a FIFO: mode=%v", info.Mode())
	}
	if strings.TrimSpace(module.fifo) == "" {
		t.Fatal("module FIFO path is empty")
	}
}

func TestModuleKeySeparatesDirectionAndResource(t *testing.T) {
	capture := moduleKey(audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "capture"})
	playback := moduleKey(audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "playback"})
	other := moduleKey(audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-b", Direction: "capture"})
	if capture == playback || capture == other || playback == other {
		t.Fatalf("module keys collide: %q %q %q", capture, playback, other)
	}
}
