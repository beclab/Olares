package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPackageRetiresLegacyNetworkPoliciesOnReuse(t *testing.T) {
	root := "../../../.."
	dist := filepath.Join(t.TempDir(), "dist")
	config := filepath.Join(dist, "wizard/config")
	const manifest = "network-policy-controller.yaml"
	pins := map[string]string{}
	for i, name := range []string{"auth", "envoy-gateway", "app-service", "bfl", "l4-bfl-proxy"} {
		pins[name] = "beclab/" + name + "@sha256:" + strings.Repeat(string("abcde"[i]), 64)
		t.Setenv("OLARES_"+strings.ToUpper(strings.ReplaceAll(name, "-", "_"))+"_IMAGE", pins[name])
	}
	// This test stages the real source tree. Once a release lock is committed,
	// its reviewed references take precedence over the fixture environment.
	data, err := os.ReadFile(filepath.Join(root, "build/direct-auth-images.json"))
	if err == nil {
		pins = nil
		if err := json.Unmarshal(data, &pins); err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(root, "cli/pkg/bootstrap/trafficpolicy/olares-traffic-policy-controller.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want = regexp.MustCompile(`beclab/app-service(?::[\w.-]+|@sha256:[0-9a-f]{64})`).ReplaceAll(want, []byte(pins["app-service"]))
	run := func() {
		t.Helper()
		cmd := exec.Command("bash", "build/package.sh")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "DIST_PATH="+dist)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("package: %v\n%s", err, out)
		}
		assertNoPackagedMeshTemplates(t, config)
		got, err := os.ReadFile(filepath.Join(config, manifest))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("packaged controller differs from source: %v", err)
		}
		// The CLI embeds the active bootstrap. Both installation phases must
		// select the same app-service image in a clean or reused bundle.
		stateful, err := os.ReadFile(filepath.Join(config, "os-framework/templates/deploy/appservice_deploy.yaml"))
		if err != nil || !bytes.Contains(stateful, []byte(pins["app-service"])) || !bytes.Contains(got, []byte(pins["app-service"])) {
			t.Fatalf("bootstrap and app-service must share the packaged image digest: %v", err)
		}
		wizard, err := os.ReadFile(filepath.Join(config, "apps/wizard/templates/wizard_ingress.yaml"))
		if err != nil || bytes.Contains(wizard, []byte("kind:")) {
			t.Fatal("packaged Wizard still writes mesh policy", err)
		}
		if _, err := os.Lstat(filepath.Join(config, "apps/systemserver")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	run()
	if err := os.WriteFile(filepath.Join(config, "apps/wizard/templates/wizard_ingress.yaml"), []byte("kind: AuthorizationPolicy"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"apps/systemserver/templates/activation-mesh.yaml", "launcher/templates/bfl-api-mtls.yaml", "os-framework/templates/deploy/l4-mtls-channel.yaml"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(config, file)), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(config, file), []byte("apiVersion: policy.linkerd.io/v1beta3\nkind: Server\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stale := []string{
		"apps/systemserver/Chart.yaml",
		"apps/infisical/templates/provider-mesh.yaml",
		"apps/infisical/templates/traffic-policy-enrollment.yaml",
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
	native := t.TempDir()
	if err := NewManager(root, native).Package(); err != nil {
		t.Fatal(err)
	}
	for path, component := range map[string]string{
		manifest: "app-service",
		"os-framework/templates/deploy/appservice_deploy.yaml": "app-service",
		"os-framework/templates/deploy/eg-control-plane.yaml":  "envoy-gateway",
		"os-framework/values.yaml":                             "auth",
		"launcher/l4-proxy-release.yaml":                       "l4-bfl-proxy",
		"launcher/templates/bfl_deploy.yaml":                   "bfl",
	} {
		shell, err := os.ReadFile(filepath.Join(config, path))
		if err != nil {
			t.Fatal(err)
		}
		goBundle, err := os.ReadFile(filepath.Join(native, "wizard/config", path))
		if err != nil || !bytes.Equal(shell, goBundle) || !bytes.Contains(goBundle, []byte(pins[component])) {
			t.Errorf("inconsistent %s in %s: %v", component, path, err)
		}
	}
	for _, path := range stale {
		if _, err := os.Stat(filepath.Join(native, "wizard/config", path)); !os.IsNotExist(err) {
			t.Errorf("Go bundle retained %s: %v", path, err)
		}
	}
}

// Scan the complete packaged charts, including conditionals that aren't enabled
// by the fresh-install values. Admission CEL, RBAC and CRD schemas may mention
// the group without defining a Linkerd policy instance.
func assertNoPackagedMeshTemplates(t *testing.T, root string) {
	t.Helper()
	policy := regexp.MustCompile(`(?m)^apiVersion:\s*["']?policy\.linkerd\.io/`)
	route := regexp.MustCompile(`(?m)^kind:\s*["']?HTTPRoute\b`)
	parent := regexp.MustCompile(`(?m)^\s*(-\s*)?(kind:\s*["']?Server\b|group:\s*["']?policy\.linkerd\.io\b)`)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.Contains(filepath.ToSlash(path), "/templates/") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if d.Name() == "traffic-policy-enrollment.yaml" {
			for _, option := range []string{".Values", "traffic.olares.io/mesh-options", "traffic.olares.io/receiver-pinned"} {
				if bytes.Contains(data, []byte(option)) {
					t.Errorf("packaged enrollment %s consumes an installation option %s", path, option)
				}
			}
		}
		for _, doc := range bytes.Split(data, []byte("\n---")) {
			if policy.Match(doc) || route.Match(doc) && parent.Match(doc) {
				t.Errorf("packaged Helm template defines a Linkerd resource: %s", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
