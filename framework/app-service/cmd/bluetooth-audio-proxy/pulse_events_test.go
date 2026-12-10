package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCaptureWaitFollowsPulseEventsInsteadOfPolling(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FAKE_PULSE_DIR", dir)
	installFakePactl(t, `
case "$3" in
subscribe)
	echo "Event 'change' on sink-input #1"
	while [ ! -f "$FAKE_PULSE_DIR/running" ]; do sleep 0.05; done
	echo "Event 'change' on source #5"
	exec sleep 30
	;;
list)
	echo call >> "$FAKE_PULSE_DIR/list-calls"
	state=SUSPENDED
	[ -f "$FAKE_PULSE_DIR/running" ] && state=RUNNING
	printf '5\tolares_bt_capture.x\tmodule-pipe-source.c\ts16le 1ch 48000Hz\t%s\n' "$state"
	;;
esac`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &proxy{server: "unix:" + filepath.Join(dir, "pulse"), events: newPulseEvents()}
	go p.events.run(ctx, p.server)
	done := make(chan error, 1)
	go func() { done <- p.waitForPulseObjectRunning(ctx, "sources", "olares_bt_capture.x") }()

	time.Sleep(time.Second)
	if calls := listCalls(t, dir); calls > 3 {
		t.Fatalf("pactl list ran %d times in 1s while nothing changed", calls)
	}
	if err := os.WriteFile(filepath.Join(dir, "running"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(pulseStateResyncInterval / 2):
		t.Fatal("source event did not wake the waiter before the fallback resync")
	}
}

func listCalls(t *testing.T, dir string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "list-calls"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "call")
}
