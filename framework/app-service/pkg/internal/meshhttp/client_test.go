package meshhttp

import "testing"

func TestIsolatedClients(t *testing.T) {
	a, b := New("files-server", "os-framework"), New("middleware-operator", "os-platform")
	a.SetHeader("X-Bfl-User", "alice")
	if transport.Proxy != nil || b.Header.Get("X-Bfl-User") != "" || b.Header.Get("l5d-require-id") != "middleware-operator.os-platform.serviceaccount.identity.os-mesh.cluster.local" || a.GetClient() == b.GetClient() || a.GetClient().Transport != b.GetClient().Transport {
		t.Fatal("unsafe client sharing")
	}
}
