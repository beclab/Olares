package audiobroker

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestRelevantBlueZSignalIgnoresScanNoise(t *testing.T) {
	properties := propertiesIface + ".PropertiesChanged"
	cases := []struct {
		name   string
		signal *dbus.Signal
		want   bool
	}{
		{"RSSI update", &dbus.Signal{Name: properties, Body: []interface{}{blueZDeviceIface, map[string]dbus.Variant{"RSSI": dbus.MakeVariant(int16(-60))}, []string{}}}, false},
		{"device connected", &dbus.Signal{Name: properties, Body: []interface{}{blueZDeviceIface, map[string]dbus.Variant{"Connected": dbus.MakeVariant(true)}, []string{}}}, true},
		{"adapter powered", &dbus.Signal{Name: properties, Body: []interface{}{blueZAdapterIface, map[string]dbus.Variant{"Powered": dbus.MakeVariant(false)}, []string{}}}, true},
		{"adapter discovering", &dbus.Signal{Name: properties, Body: []interface{}{blueZAdapterIface, map[string]dbus.Variant{"Discovering": dbus.MakeVariant(true)}, []string{}}}, false},
		{"transport state", &dbus.Signal{Name: properties, Body: []interface{}{blueZMediaIface, map[string]dbus.Variant{"State": dbus.MakeVariant("active")}, []string{}}}, true},
		{"discovered device", &dbus.Signal{Name: objectManager + ".InterfacesAdded", Body: []interface{}{dbus.ObjectPath("/org/bluez/hci0/dev_AA"), map[string]map[string]dbus.Variant{blueZDeviceIface: {}}}}, false},
		{"transport added", &dbus.Signal{Name: objectManager + ".InterfacesAdded", Body: []interface{}{dbus.ObjectPath("/org/bluez/hci0/dev_AA/fd0"), map[string]map[string]dbus.Variant{blueZMediaIface: {}}}}, true},
		{"adapter removed", &dbus.Signal{Name: objectManager + ".InterfacesRemoved", Body: []interface{}{dbus.ObjectPath("/org/bluez/hci0"), []string{blueZAdapterIface}}}, true},
		{"bluetoothd restarted", &dbus.Signal{Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []interface{}{blueZService, ":1.5", ":1.9"}}, true},
		{"malformed", &dbus.Signal{Name: properties}, false},
	}
	for _, tc := range cases {
		if got := relevantBlueZSignal(tc.signal); got != tc.want {
			t.Errorf("%s: relevant = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPulseSubscriptionRunsOnlyWhileEnabled(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pactl"), []byte(`#!/bin/sh
echo started >> "$FAKE_PULSE_LOG"
echo "Event 'change' on source-output #3"
echo "Event 'new' on card #1"
exec sleep 30
`), 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "log")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	environment := append(os.Environ(), "FAKE_PULSE_LOG="+logPath)

	var notified atomic.Int32
	subscription := &pulseSubscription{environment: environment, notify: func() { notified.Add(1) }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	subscription.set(ctx, false)
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("pactl subscribe started without Bluetooth devices")
	}

	subscription.set(ctx, true)
	deadline := time.Now().Add(5 * time.Second)
	for notified.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	// One notification for the (re)subscription and one for the card event;
	// the source-output event cannot change endpoints.
	if got := notified.Load(); got != 2 {
		t.Fatalf("notifications = %d, want 2", got)
	}

	stopped := make(chan struct{})
	go func() {
		subscription.set(ctx, false)
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("disabling the subscription did not stop pactl")
	}
}
