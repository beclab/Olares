package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
)

func installFakePactl(t *testing.T, script string) {
	t.Helper()
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "pactl"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// fakeBroker accepts one stream and, for capture, sends audio until the proxy
// goes away. Nothing reads or writes the FIFO, so the proxy blocks on it.
func fakeBroker(t *testing.T, socket string, accepted chan<- struct{}) {
	t.Helper()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		var request audiobroker.BrokerRequest
		if err := json.NewDecoder(bufio.NewReader(connection)).Decode(&request); err != nil {
			return
		}
		_ = audiobroker.WriteControlMessage(connection, audiobroker.BrokerResponse{OK: true})
		close(accepted)
		if request.Operation != audiobroker.OperationCapture {
			_, _ = connection.Read(make([]byte, 1))
			return
		}
		chunk := make([]byte, 32*1024)
		for {
			if _, err := connection.Write(chunk); err != nil {
				return
			}
		}
	}()
}

func TestForwardOnceReleasesBlockedFIFOOnRevocation(t *testing.T) {
	for _, direction := range []string{"capture", "playback"} {
		t.Run(direction, func(t *testing.T) {
			installFakePactl(t, "exit 1")
			dir, err := os.MkdirTemp("/tmp", "audio-proxy-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			fifo := filepath.Join(dir, "stream.fifo")
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			socket := filepath.Join(dir, "broker.sock")
			accepted := make(chan struct{})
			fakeBroker(t, socket, accepted)

			p := &proxy{config: config{BrokerSocket: socket}, server: "unix:" + filepath.Join(dir, "pulse")}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := p.forwardOnce(ctx, audiobroker.BluetoothAudioCapabilityAuthorization{
					Ref: "audio-a", Direction: direction, Ticket: "ticket",
				}, fifo, "olares_bt_"+direction)
				done <- err
			}()
			select {
			case <-accepted:
			case <-time.After(5 * time.Second):
				t.Fatal("broker never received the stream")
			}
			// Give the copy time to block on the FIFO: playback waits for data
			// that never comes, capture fills the pipe buffer.
			time.Sleep(300 * time.Millisecond)
			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("revoked stream stayed blocked on its FIFO")
			}
		})
	}
}

func TestApplyDesiredDoesNotHoldLockWhilePactlRuns(t *testing.T) {
	installFakePactl(t, "exec sleep 30")
	runtimeDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(runtimeDir, "streams"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := &proxy{
		config: config{RuntimeDir: runtimeDir}, server: "unix:/tmp/test-pulse.sock",
		modules: map[string]activeModule{}, desired: map[string]audiobroker.BluetoothAudioCapabilityAuthorization{},
	}
	capability := audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "capture", Ticket: "ticket"}
	ctx, cancel := context.WithCancel(context.Background())
	applied := make(chan error, 1)
	go func() {
		applied <- p.applyDesired(ctx, map[string]audiobroker.BluetoothAudioCapabilityAuthorization{moduleKey(capability): capability})
	}()
	time.Sleep(200 * time.Millisecond)

	looked := make(chan bool, 1)
	go func() {
		_, exists := p.desiredCapability(moduleKey(capability))
		looked <- exists
	}()
	select {
	case exists := <-looked:
		if !exists {
			t.Fatal("desired capability was not recorded before loading the module")
		}
	case <-time.After(time.Second):
		t.Fatal("stream goroutines are blocked while pactl load-module hangs")
	}

	cancel()
	select {
	case err := <-applied:
		if err == nil {
			t.Fatal("hung load-module reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled load-module did not return")
	}
}
