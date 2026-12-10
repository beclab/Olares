package containerd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcileZotRegistryHosts(t *testing.T) {
	previous := certsDDir
	certsDDir = t.TempDir()
	t.Cleanup(func() { certsDDir = previous })

	oldUpstream := "10.0.0.10:5000"
	upstream := "10.0.0.11:5000"
	alice := "registry.alice.olares.example"
	bob := "registry.bob.olares.example"
	manual := "registry.manual.olares.example"
	for namespace, contents := range map[string]string{
		"docker.io": "server = \"https://registry-1.docker.io\"\n",
		manual:      "server = \"https://registry.manual.olares.example\"\n",
		oldUpstream: zotHostsMarker + "server = \"http://10.0.0.10:5000\"\n",
	} {
		if err := replaceRegistryHostsFile(namespace, []byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := ReconcileZotRegistryHosts([]string{alice, manual}, upstream, []byte("first")); err == nil {
		t.Fatal("expected a conflict with manual configuration")
	}
	assertZotHostsFile(t, alice, upstream, "b2xhcmVzLW5vZGU6Zmlyc3Q=")
	if _, err := os.Stat(registryHostsPath(oldUpstream)); !os.IsNotExist(err) {
		t.Fatalf("legacy IP registry config still exists: %v", err)
	}
	if err := ensureRegistryNotZotManaged(alice); err == nil {
		t.Fatal("expected user changes to be rejected for zot-managed hosts")
	}

	if err := ReconcileZotRegistryHosts([]string{alice, bob}, upstream, []byte("second")); err != nil {
		t.Fatal(err)
	}
	assertZotHostsFile(t, alice, upstream, "b2xhcmVzLW5vZGU6c2Vjb25k")
	assertZotHostsFile(t, bob, upstream, "b2xhcmVzLW5vZGU6c2Vjb25k")
	if _, err := os.Stat(filepath.Join(certsDDir, upstream)); !os.IsNotExist(err) {
		t.Fatalf("created an IP-based registry namespace: %v", err)
	}

	if err := ReconcileZotRegistryHosts([]string{bob}, upstream, []byte("second")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(registryHostsPath(alice)); !os.IsNotExist(err) {
		t.Fatalf("removed user registry still exists: %v", err)
	}
	if err := ReconcileZotRegistryHosts(nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(registryHostsPath(bob)); !os.IsNotExist(err) {
		t.Fatalf("removed credential left a registry config: %v", err)
	}
	for namespace, want := range map[string]string{
		"docker.io": "server = \"https://registry-1.docker.io\"\n",
		manual:      "server = \"https://registry.manual.olares.example\"\n",
	} {
		if got, err := os.ReadFile(registryHostsPath(namespace)); err != nil || string(got) != want {
			t.Errorf("unmanaged configuration %s was changed: %v", namespace, err)
		}
	}
}

func assertZotHostsFile(t *testing.T, alias, endpoint, credential string) {
	t.Helper()
	path := registryHostsPath(alias)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), zotHostsMarker) ||
		!strings.Contains(string(got), "server = \"http://"+endpoint+"\"") ||
		!strings.Contains(string(got), "capabilities = [\"pull\", \"resolve\"]") ||
		!strings.Contains(string(got), "Basic "+credential) {
		t.Fatalf("unexpected generated configuration for %s", alias)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected a mode 0600 file for %s: %v", alias, err)
	}
}
