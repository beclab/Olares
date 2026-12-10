package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
)

// fakeModulePactl records every call. load-module fails for a sink or source
// name listed in $PACTL_FAIL, and list prints $PACTL_MODULES.
const fakeModulePactl = `echo "$*" >> "$PACTL_LOG"
[ "$1" = "-s" ] && shift 2
case "$1" in
list)
	[ -f "$PACTL_MODULES" ] && cat "$PACTL_MODULES"
	exit 0 ;;
unload-module)
	exit 0 ;;
load-module)
	for arg in "$@"; do
		case "$arg" in
		*_name=*) name="${arg#*_name=}" ;;
		esac
	done
	if [ -f "$PACTL_FAIL" ] && grep -qx "$name" "$PACTL_FAIL"; then
		echo "module initialization failed" >&2
		exit 1
	fi
	echo 100
	exit 0 ;;
esac`

type modulePactl struct {
	log, fail, modules string
}

func installModulePactl(t *testing.T) modulePactl {
	t.Helper()
	dir := t.TempDir()
	fake := modulePactl{
		log:     filepath.Join(dir, "calls"),
		fail:    filepath.Join(dir, "fail"),
		modules: filepath.Join(dir, "modules"),
	}
	t.Setenv("PACTL_LOG", fake.log)
	t.Setenv("PACTL_FAIL", fake.fail)
	t.Setenv("PACTL_MODULES", fake.modules)
	installFakePactl(t, fakeModulePactl)
	return fake
}

func (f modulePactl) calls(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(f.log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func objectName(capability audiobroker.BluetoothAudioCapabilityAuthorization) string {
	return "olares_bt_" + capability.Direction + "." + moduleKey(capability)
}

func newTestProxy(t *testing.T) *proxy {
	t.Helper()
	runtimeDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(runtimeDir, "streams"), 0o700); err != nil {
		t.Fatal(err)
	}
	return &proxy{
		config: config{RuntimeDir: runtimeDir, BrokerSocket: filepath.Join(runtimeDir, "missing-broker.sock")},
		server: "unix:/tmp/test-pulse.sock", modules: map[string]activeModule{},
		desired: map[string]audiobroker.BluetoothAudioCapabilityAuthorization{},
	}
}

func TestLoadFailureOfOneCapabilityKeepsOthersAndIsRetried(t *testing.T) {
	fake := installModulePactl(t)
	p := newTestProxy(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	running := audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "playback", Ticket: "ticket-a"}
	broken := audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-b", Direction: "capture", Ticket: "ticket-b"}
	added := audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-c", Direction: "playback", Ticket: "ticket-c"}
	var runningCancelled atomic.Bool
	p.desired[moduleKey(running)] = running
	p.modules[moduleKey(running)] = activeModule{index: "1", cancel: func() { runningCancelled.Store(true) }}
	if err := os.WriteFile(fake.fail, []byte(objectName(broken)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	snapshot := deviceaccess.Response{Capabilities: []deviceaccess.Capability{
		{Ref: running.Ref, Direction: running.Direction, Ticket: running.Ticket},
		{Ref: broken.Ref, Direction: broken.Direction, Ticket: broken.Ticket},
		{Ref: added.Ref, Direction: added.Direction, Ticket: added.Ticket},
	}}
	if err := p.acceptAgentSnapshot(ctx, snapshot); err != nil {
		t.Fatalf("a local load failure ended the agent watch: %v", err)
	}
	p.mu.Lock()
	_, hasRunning := p.modules[moduleKey(running)]
	_, hasBroken := p.modules[moduleKey(broken)]
	_, hasAdded := p.modules[moduleKey(added)]
	p.mu.Unlock()
	if !hasRunning || runningCancelled.Load() {
		t.Fatal("the running stream was revoked because another capability failed to load")
	}
	if !hasAdded {
		t.Fatal("a capability after the failing one was not loaded")
	}
	if hasBroken {
		t.Fatal("the failing capability was recorded as loaded")
	}

	if err := p.loadMissing(ctx); err == nil {
		t.Fatal("retry reported success while the capability still fails")
	}
	if err := os.Remove(fake.fail); err != nil {
		t.Fatal(err)
	}
	if err := p.loadMissing(ctx); err != nil {
		t.Fatalf("retry after recovery: %v", err)
	}
	p.mu.Lock()
	_, hasBroken = p.modules[moduleKey(broken)]
	p.mu.Unlock()
	if !hasBroken {
		t.Fatal("the recovered capability was not loaded by the retry")
	}
}

func TestRetryDoesNotRestoreRevokedCapability(t *testing.T) {
	fake := installModulePactl(t)
	p := newTestProxy(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	revoked := audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "capture", Ticket: "ticket-a"}
	if err := os.WriteFile(fake.fail, []byte(objectName(revoked)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = p.applyDesired(ctx, map[string]audiobroker.BluetoothAudioCapabilityAuthorization{moduleKey(revoked): revoked})
	_ = p.applyDesired(ctx, map[string]audiobroker.BluetoothAudioCapabilityAuthorization{})
	if err := os.Remove(fake.fail); err != nil {
		t.Fatal(err)
	}
	if err := p.loadMissing(ctx); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.modules) != 0 || len(p.desired) != 0 {
		t.Fatalf("retry restored a revoked capability: modules=%v desired=%v", p.modules, p.desired)
	}
}

func TestStartModuleUnloadsStaleModuleWithSameName(t *testing.T) {
	fake := installModulePactl(t)
	p := newTestProxy(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	capability := audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "playback", Ticket: "ticket"}
	modules := "7\tmodule-null-sink\tsink_name=other\n" +
		"42\tmodule-pipe-sink\tsink_name=" + objectName(capability) + " file=/tmp/old.fifo format=s16le\n"
	if err := os.WriteFile(fake.modules, []byte(modules), 0o600); err != nil {
		t.Fatal(err)
	}
	module, err := p.startModule(ctx, capability)
	if err != nil {
		t.Fatal(err)
	}
	module.cancel()

	unloaded, loaded := -1, -1
	for i, call := range fake.calls(t) {
		switch {
		case strings.HasSuffix(call, "unload-module 42"):
			unloaded = i
		case strings.HasSuffix(call, "unload-module 7"):
			t.Fatal("an unrelated module was unloaded")
		case strings.Contains(call, "load-module module-pipe-sink"):
			loaded = i
		}
	}
	if unloaded < 0 || loaded < 0 || unloaded > loaded {
		t.Fatalf("stale module must be unloaded before loading: calls=%v", fake.calls(t))
	}
}

func TestStartModuleDoesNotLoadWhenFIFOPathIsOccupied(t *testing.T) {
	fake := installModulePactl(t)
	p := newTestProxy(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	capability := audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "capture", Ticket: "ticket"}
	occupied := filepath.Join(p.config.RuntimeDir, "streams", moduleKey(capability)+".fifo")
	if err := os.MkdirAll(filepath.Join(occupied, "blocker"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := p.startModule(ctx, capability); err == nil {
		t.Fatal("module start succeeded with an occupied FIFO path")
	}
	for _, call := range fake.calls(t) {
		if strings.Contains(call, "load-module") {
			t.Fatalf("PulseAudio was asked to load a module whose FIFO cannot be created: %q", call)
		}
	}

	if err := os.RemoveAll(occupied); err != nil {
		t.Fatal(err)
	}
	module, err := p.startModule(ctx, capability)
	if err != nil {
		t.Fatalf("start after the path was freed: %v", err)
	}
	module.cancel()
}

func TestAgentWatchFailureStillRevokesEverything(t *testing.T) {
	fake := installModulePactl(t)
	p := newTestProxy(t)
	p.config.AgentTokenFile = filepath.Join(t.TempDir(), "missing-token")
	capability := audiobroker.BluetoothAudioCapabilityAuthorization{Ref: "audio-a", Direction: "playback", Ticket: "ticket"}
	var cancelled atomic.Bool
	p.mu.Lock()
	p.desired[moduleKey(capability)] = capability
	p.modules[moduleKey(capability)] = activeModule{index: "9", cancel: func() { cancelled.Store(true) }}
	p.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.watchAgent(ctx)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !cancelled.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if !cancelled.Load() {
		t.Fatal("losing the authorization watch did not revoke the running stream")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.modules) != 0 || len(p.desired) != 0 {
		t.Fatalf("modules=%v desired=%v", p.modules, p.desired)
	}
	unloaded := false
	for _, call := range fake.calls(t) {
		unloaded = unloaded || strings.HasSuffix(call, "unload-module 9")
	}
	if !unloaded {
		t.Fatal("revoked module was not unloaded")
	}
}
