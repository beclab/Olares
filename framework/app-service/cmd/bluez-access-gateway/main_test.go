package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMakeProxySocketAccessible(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bluez-gateway-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "system_bus_socket")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := makeProxySocketAccessible(context.Background(), path, time.Second); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o666 {
		t.Fatalf("proxy socket mode = %04o, want 0666", got)
	}
}

func TestEventFromProxyLog(t *testing.T) {
	refs := map[string]string{"hci0": "devices.bytetrade.io/bluetooth-p-adapter"}
	event, ok := eventFromProxyLog("C12: -> org.bluez call org.bluez.Device1.Connect at /org/bluez/hci0/dev_80_E4_02_15_90_D0", refs)
	if !ok {
		t.Fatal("expected Connect log to produce an event")
	}
	if event.Operation != "connect" || event.Adapter != "hci0" || event.Address != "80:E4:02:15:90:D0" || event.AdapterRef != refs["hci0"] {
		t.Fatalf("unexpected event: %#v", event)
	}
	if _, ok := eventFromProxyLog("C13: -> org.bluez call org.bluez.Device1.Connect at /org/bluez/hci1/dev_80_E4_02_15_90_D0", refs); ok {
		t.Fatal("event for an ungranted adapter was accepted")
	}
	if _, ok := eventFromProxyLog("C14: -> org.bluez call org.freedesktop.DBus.Properties.GetAll at /org/bluez/hci0/dev_80_E4_02_15_90_D0", refs); ok {
		t.Fatal("read-only call produced a session event")
	}
}

func TestProxyPolicyDoesNotAllowRemoveDevice(t *testing.T) {
	args := strings.Join(proxyPolicyArgs([]string{"hci0"}), " ")
	if strings.Contains(args, "RemoveDevice") || strings.Contains(args, "--talk=org.bluez") {
		t.Fatalf("policy grants unsafe broad or RemoveDevice access: %s", args)
	}
	if !strings.Contains(args, "Device1.Pair@/org/bluez/hci0/*") || !strings.Contains(args, "Adapter1.StartDiscovery@/org/bluez/hci0") {
		t.Fatalf("policy is missing required adapter-scoped calls: %s", args)
	}
	if !strings.Contains(args, "AgentManager1.RegisterAgent@/org/bluez") || !strings.Contains(args, "AgentManager1.UnregisterAgent@/org/bluez") {
		t.Fatalf("policy is missing the pairing-agent lifecycle calls: %s", args)
	}
	if strings.Contains(args, "AgentManager1.RequestDefaultAgent") {
		t.Fatalf("policy unnecessarily allows changing the default pairing agent: %s", args)
	}
}
