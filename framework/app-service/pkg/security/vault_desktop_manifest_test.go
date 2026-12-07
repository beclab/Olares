package security

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	syaml "sigs.k8s.io/yaml"
)

func TestDesktopStagesOnlyTheVaultPublicRPC(t *testing.T) {
	const chart = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml"
	values := map[string]any{
		"bfl":       map[string]any{"username": "alice"},
		"userspace": map[string]any{"appCache": "/cache", "appData": "/app", "userData": "/user"},
	}
	resources, err := renderMeshManifestsInNamespace(t, "user-space-alice", true, values, chart)
	if err != nil {
		t.Fatal(err)
	}
	var deploy appsv1.Deployment
	raw := resources["Deployment/olares-app-deployment"]
	data, err := syaml.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := syaml.Unmarshal(data, &deploy); err != nil {
		t.Fatal(err)
	}
	inits := deploy.Spec.Template.Spec.InitContainers
	i := slices.IndexFunc(inits, func(c corev1.Container) bool { return c.Name == "olares-app-init" })
	if i < 0 {
		t.Fatal("missing desktop asset initializer")
	}
	init := inits[i]
	if init.WorkingDir != "/apps" || len(init.Command) < 3 || init.Command[len(init.Command)-1] != "/www" {
		t.Fatal("desktop asset staging must use the image assets and the shared frontend volume")
	}

	const provider = "proxy_pass http://vault:28080;"
	const rpc = "    location /server {\n        " + provider + "\n    }\n"
	const admin = "    location /vault {\n        " + provider + "\n    }\n"
	const receiver = "proxy_pass http://vault-server.os-framework.svc.cluster.local:3000;"
	for _, tc := range []struct {
		name, block string
		valid       bool
	}{
		{"public RPC and separate admin", rpc + admin, true},
		{"only admin", admin, false},
		{"ambiguous RPC", rpc + rpc, false},
		{"changed upstream", strings.Replace(rpc, ":28080", ":3010", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, dest := t.TempDir(), t.TempDir()
			if err := os.Mkdir(filepath.Join(source, "nginxs"), 0755); err != nil {
				t.Fatal(err)
			}
			for name, block := range map[string]string{"vault.conf": tc.block, "settings.conf": admin} {
				if err := os.WriteFile(filepath.Join(source, "nginxs", name), []byte(block), 0644); err != nil {
					t.Fatal(err)
				}
			}
			args := slices.Clone(init.Command)
			args[len(args)-1] = dest
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Dir = source
			out, err := cmd.CombinedOutput()
			if !tc.valid {
				if err == nil || !strings.Contains(string(out), "Unexpected Vault frontend RPC configuration") {
					t.Fatalf("unexpected staging result: %v %s", err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("staging: %v %s", err, out)
			}
			site, err := os.ReadFile(filepath.Join(dest, "nginxs", "vault.conf"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(site), receiver) != 1 || !strings.Contains(string(site), admin) ||
				!strings.Contains(string(site), "limit_except POST { deny all; }") ||
				!strings.Contains(string(site), "if ($uri !~ ^/server/?$) { return 404; }") ||
				!strings.Contains(string(site), "proxy_pass_request_headers off;") {
				t.Fatalf("unexpected public RPC site: %s", site)
			}
			settings, err := os.ReadFile(filepath.Join(dest, "nginxs", "settings.conf"))
			if err != nil || string(settings) != admin {
				t.Fatalf("Settings admin upstream changed: %q, %v", settings, err)
			}
		})
	}
}
