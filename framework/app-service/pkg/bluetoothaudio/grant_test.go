package bluetoothaudio

import (
	"path/filepath"
	"testing"
)

func TestBluetoothAudioGrantScope(t *testing.T) {
	grant := Grant{
		ApplicationUID: "app-one", Workload: "worker", Container: "media", Node: "node-one",
		Access: []Access{{Type: Playback, Ref: "headset-one"}, {Type: Capture, Ref: "headset-one"}},
	}
	first, err := grant.SocketDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(first) != HostDirectory {
		t.Fatalf("directory is outside provider root: %s", first)
	}
	grant.Access[0], grant.Access[1] = grant.Access[1], grant.Access[0]
	second, err := grant.SocketDirectory()
	if err != nil || second != first {
		t.Fatalf("reordering changed the scope: %q, %v", second, err)
	}
	grant.Access = grant.Access[:1]
	third, err := grant.SocketDirectory()
	if err != nil || third == first {
		t.Fatalf("dropping a grant retained the same scope: %q, %v", third, err)
	}
	grant.Access[0].Type = "device.bluetooth"
	if _, err := grant.SocketDirectory(); err == nil {
		t.Fatal("adapter permission accepted as audio access")
	}
}
