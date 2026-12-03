package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
)

type fragmentedReader struct {
	chunks [][]byte
}

func (r *fragmentedReader) Read(data []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	chunk := r.chunks[0]
	r.chunks = r.chunks[1:]
	return copy(data, chunk), nil
}

type frameRecordingWriter struct {
	bytes.Buffer
	frameSize int
	writes    []int
}

func (w *frameRecordingWriter) Write(data []byte) (int, error) {
	w.writes = append(w.writes, len(data))
	if len(data)%w.frameSize != 0 {
		return 0, errors.New("unaligned write")
	}
	return w.Buffer.Write(data)
}

func TestCopyAudioFramesAlignsFragmentedReads(t *testing.T) {
	source := &fragmentedReader{chunks: [][]byte{{0}, {1, 2, 3}, {4, 5}, {6}, {7, 8, 9, 10, 11}}}
	destination := &frameRecordingWriter{frameSize: 4}
	written, err := copyAudioFrames(destination, source, 4)
	if err != nil {
		t.Fatalf("copy audio frames: %v", err)
	}
	want := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	if written != int64(len(want)) || !bytes.Equal(destination.Bytes(), want) {
		t.Fatalf("written=%d data=%v", written, destination.Bytes())
	}
	for _, size := range destination.writes {
		if size%4 != 0 {
			t.Fatalf("unaligned write size %d", size)
		}
	}
}

func TestCopyAudioFramesRejectsTrailingPartialFrame(t *testing.T) {
	destination := &frameRecordingWriter{frameSize: 2}
	_, err := copyAudioFrames(destination, bytes.NewReader([]byte{0, 1, 2}), 2)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error=%v, want unexpected EOF", err)
	}
}

func TestPulseObjectIsRunning(t *testing.T) {
	output := []byte("0\tolares_bt_capture.first\tmodule-pipe-source.c\ts16le 1ch 48000Hz\tIDLE\n" +
		"1\tolares_bt_capture.second\tmodule-pipe-source.c\ts16le 1ch 48000Hz\tRUNNING\n")
	if pulseObjectIsRunning(output, "olares_bt_capture.first") {
		t.Fatal("idle source reported as running")
	}
	if !pulseObjectIsRunning(output, "olares_bt_capture.second") {
		t.Fatal("running source was not detected")
	}
	if pulseObjectIsRunning(output, "olares_bt_capture.missing") {
		t.Fatal("missing source reported as running")
	}
}

func TestDrainFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	holder, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	want := bytes.Repeat([]byte{1, 2, 3, 4}, 1024)
	if _, err := holder.Write(want); err != nil {
		t.Fatal(err)
	}
	drained, err := drainFIFO(path)
	if err != nil {
		t.Fatal(err)
	}
	// A FIFO can have another reader (the PulseAudio module in production, and
	// the O_RDWR holder here), so the exact reader that consumes each byte is
	// not deterministic. The drain must consume queued data without blocking.
	if drained <= 0 || drained > int64(len(want)) {
		t.Fatalf("drained=%d, written=%d", drained, len(want))
	}
}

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
	defer cancel()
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

func TestAgentCapabilitiesCarryTicketsAndFilterDirections(t *testing.T) {
	snapshot := deviceaccess.Response{Capabilities: []deviceaccess.Capability{
		{Ref: "audio-a", Direction: "capture", Ticket: "signed-ticket"},
		{Ref: "audio-a", Direction: "metadata", Ticket: "ignored"},
	}}
	capabilities := agentCapabilities(snapshot)
	if len(capabilities) != 1 {
		t.Fatalf("capabilities=%v", capabilities)
	}
	for _, capability := range capabilities {
		if capability.Ticket != "signed-ticket" || capability.Direction != "capture" {
			t.Fatalf("capability=%+v", capability)
		}
	}
}

func TestAgentCapabilitiesSkipOnlyCapabilityWithoutTicket(t *testing.T) {
	capabilities := agentCapabilities(deviceaccess.Response{Capabilities: []deviceaccess.Capability{
		{Ref: "audio-a", Direction: "capture"},
		{Ref: "audio-b", Direction: "playback", Ticket: "signed-ticket"},
	}})
	if len(capabilities) != 1 {
		t.Fatalf("capabilities=%v", capabilities)
	}
	for _, capability := range capabilities {
		if capability.Ref != "audio-b" {
			t.Fatalf("capability without ticket was accepted: %+v", capability)
		}
	}
}
