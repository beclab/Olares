package app

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPackageRetiresLegacyNetworkPoliciesOnReuse(t *testing.T) {
	root := "../../../.."
	dist := filepath.Join(t.TempDir(), "dist")
	config := filepath.Join(dist, "wizard/config")
	const manifest = "network-policy-controller.yaml"
	want, err := os.ReadFile(filepath.Join(root, "build/base-package/wizard/config", manifest))
	if err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		cmd := exec.Command("bash", "build/package.sh")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "DIST_PATH="+dist)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("package: %v\n%s", err, out)
		}
		got, err := os.ReadFile(filepath.Join(config, manifest))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("packaged controller differs from source: %v", err)
		}
	}
	run()
	stale := []string{
		"network-bootstrap/Chart.yaml",
		"settings/templates/network-bootstrap-owner.yaml",
		"os-framework/templates/deploy/app-gateway-mesh-np-os-gateway.yaml",
		"os-framework/templates/deploy/app-gateway-mesh-np-os-mesh.yaml",
		"os-framework/templates/deploy/app-gateway-jwks-egress.yaml",
		"os-framework/templates/deploy/appservice_api_mesh.yaml",
		"os-framework/templates/deploy/auth_backend_http_mesh.yaml",
		"os-framework/templates/deploy/files_backend_http_mesh.yaml",
		"os-framework/templates/deploy/market_backend_mesh.yaml",
		"os-framework/templates/deploy/vault_rpc_mesh.yaml",
		"os-platform/templates/deploy/middleware_http_mesh.yaml",
		"os-platform/templates/deploy/middleware_native_ingress.yaml",
	}
	const keep = "os-framework/templates/deploy/extra-component.yaml"
	for _, file := range append([]string{keep, manifest}, stale...) {
		path := filepath.Join(config, file)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("previous build"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run()
	for _, file := range stale {
		if _, err := os.Stat(filepath.Join(config, file)); !os.IsNotExist(err) {
			t.Errorf("retired file %s: expected absence, got %v", file, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(config, keep)); err != nil || string(got) != "previous build" {
		t.Fatalf("unrelated staged content changed: %v", err)
	}
}
