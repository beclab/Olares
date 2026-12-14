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

	"github.com/stretchr/testify/require"
)

func desktopAssetInit(t *testing.T) corev1.Container {
	t.Helper()
	const chart = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml"
	values := map[string]any{
		"bfl":       map[string]any{"username": "alice"},
		"userspace": map[string]any{"appCache": "/cache", "appData": "/app", "userData": "/user"},
	}
	resources, err := renderMeshManifestsInNamespace(t, "user-space-alice", true, values, chart)
	require.NoError(t, err)
	var deploy appsv1.Deployment
	raw := resources["Deployment/olares-app-deployment"]
	data, err := syaml.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, syaml.Unmarshal(data, &deploy))
	inits := deploy.Spec.Template.Spec.InitContainers
	i := slices.IndexFunc(inits, func(c corev1.Container) bool { return c.Name == "olares-app-init" })
	if i < 0 {
		t.Fatal("missing desktop asset initializer")
	}
	init := inits[i]
	if init.WorkingDir != "/apps" || len(init.Command) < 3 || init.Command[len(init.Command)-1] != "/www" {
		t.Fatal("desktop asset staging must use the image assets and the shared frontend volume")
	}

	return init
}

const marketProvider = "upstream AppstoreBackendServer {\n  server market:28080;\n}\n    location /app-store/ {\n        proxy_pass http://AppstoreBackendServer;\n    }\n"
const settingsBackup = "upstream BackupServer {\n  server backup:28080;\n}\n    location /apis/backup {\n        proxy_pass http://BackupServer;\n    }\n"
const controlMiddleware = "upstream Middleware {\n  server middleware:28080;\n}\n    location /middleware {\n        proxy_pass http://Middleware;\n    }\n"

func TestDesktopStagesOnlyTheVaultPublicRPC(t *testing.T) {
	init := desktopAssetInit(t)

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
			require.NoError(t, os.Mkdir(filepath.Join(source, "nginxs"), 0755))
			for name, block := range map[string]string{"market.conf": marketProvider, "vault.conf": tc.block, "settings.conf": admin + settingsBackup, "dashboard-control-hub.conf": controlMiddleware} {
				require.NoError(t, os.WriteFile(filepath.Join(source, "nginxs", name), []byte(block), 0644))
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
			require.NoError(t, err)
			if strings.Count(string(site), receiver) != 1 || !strings.Contains(string(site), admin) ||
				!strings.Contains(string(site), "limit_except POST { deny all; }") ||
				!strings.Contains(string(site), "if ($uri !~ ^/server/?$) { return 404; }") ||
				!strings.Contains(string(site), "proxy_pass_request_headers off;") {
				t.Fatalf("unexpected public RPC site: %s", site)
			}
			settings, err := os.ReadFile(filepath.Join(dest, "nginxs", "settings.conf"))
			if err != nil || string(settings) != admin+"    location ^~ /apis/backup { return 403; }\n" {
				t.Fatalf("Settings admin upstream changed: %q, %v", settings, err)
			}
		})
	}
}

func TestDesktopWithholdsLegacyAdministration(t *testing.T) {
	init := desktopAssetInit(t)
	for _, tc := range []struct {
		name, backup, middleware string
		valid                    bool
	}{
		{"expected image", settingsBackup, controlMiddleware, true},
		{"changed backup backend", strings.ReplaceAll(settingsBackup, "BackupServer", "Other"), controlMiddleware, false},
		{"duplicate middleware", settingsBackup, controlMiddleware + controlMiddleware, false},
		{"missing middleware", settingsBackup, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, dest := t.TempDir(), t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(src, "nginxs"), 0755))
			sites := map[string]string{
				"vault.conf":  "location /server {\nproxy_pass http://vault:28080;\n}\n",
				"market.conf": marketProvider, "settings.conf": tc.backup, "dashboard-control-hub.conf": tc.middleware,
			}
			for name, body := range sites {
				require.NoError(t, os.WriteFile(filepath.Join(src, "nginxs", name), []byte(body), 0644))
			}
			args := slices.Clone(init.Command)
			args[len(args)-1] = dest
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Dir = src
			out, err := cmd.CombinedOutput()
			if !tc.valid {
				if err == nil || !strings.Contains(string(out), "Unexpected frontend location") {
					t.Fatalf("unexpected result %v: %s", err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("staging: %v %s", err, out)
			}
			for file, path := range map[string]string{"settings.conf": "/apis/backup", "dashboard-control-hub.conf": "/middleware"} {
				out, err := os.ReadFile(filepath.Join(dest, "nginxs", file))
				if err != nil || strings.TrimSpace(string(out)) != "location ^~ "+path+" { return 403; }" {
					t.Fatalf("unexpected %s: %s, %v", file, out, err)
				}
			}
		})
	}
}

func TestDesktopMarketCatalogUsesSessionCheckedReceiver(t *testing.T) {
	init := desktopAssetInit(t)
	source, dest := t.TempDir(), t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(source, "nginxs"), 0755))
	const proxy = "location /market-backend {\n    proxy_pass http://settings;\n}\n"
	for name, contents := range map[string]string{
		"desktop.conf": proxy, "settings.conf": settingsBackup + proxy,
		"market.conf": marketProvider, "dashboard-control-hub.conf": controlMiddleware,
		"vault.conf": "location /server {\nproxy_pass http://vault:28080;\n}\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(source, "nginxs", name), []byte(contents), 0644))
	}
	args := slices.Clone(init.Command)
	args[len(args)-1] = dest
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = source
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	market, err := os.ReadFile(filepath.Join(dest, "nginxs", "market.conf"))
	require.NoError(t, err)
	require.NotContains(t, string(market), "AppstoreBackendServer")
	require.NotContains(t, string(market), "market:28080")
	for _, site := range []string{"desktop.conf", "settings.conf"} {
		content, err := os.ReadFile(filepath.Join(dest, "nginxs", site))
		require.NoError(t, err)
		require.Contains(t, string(content), "location /market-backend {\n        error_page 418 = @desktop_market;\n        if ($market_desktop_allowed) { return 418; }\n    proxy_pass http://settings;")
		require.Contains(t, string(content), "location @desktop_market { include /etc/nginx/market-desktop.inc; }")
		require.Equal(t, 8, strings.Count(string(content), "include /etc/nginx/market-desktop.inc;"))
		for _, read := range []string{"data", "hash", "state", "statesimple", "pages", "categories", "search"} {
			require.Contains(t, string(content), "location = /market-backend/app-store/api/v2/market/"+read+" { include /etc/nginx/market-desktop.inc; }")
		}
	}
}

func TestMarketDesktopBindsTheGatewaySessionToTheTenant(t *testing.T) {
	const chart = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml"
	for _, tenant := range []string{"alice", "bob"} {
		values := map[string]any{"bfl": map[string]any{"username": tenant}, "userspace": map[string]any{"appCache": "/cache", "appData": "/app", "userData": "/user"}}
		objs, err := renderMeshManifestsInNamespace(t, "user-space-"+tenant, true, values, chart)
		require.NoError(t, err)
		m := objs["ConfigMap/olares-app-nginx-config"]["data"].(map[string]any)
		location := m["market-desktop.inc"].(string)
		require.Contains(t, m["nginx.conf"], "~^GET:(/market-backend)?/app-store/api/v2/settings/(system-status|market-settings|market-source)$ 1;")
		for _, line := range []string{
			"if ($http_l5d_client_id != \"app-gateway-proxy.os-gateway.serviceaccount.identity.os-mesh.cluster.local\") { return 403; }",
			"if ($http_remote_user != \"" + tenant + "\") { return 403; }",
			"if ($market_desktop_allowed = 0) { return 403; }", "if ($market_desktop_json = 0) { return 415; }",
			"proxy_pass_request_headers off;", "proxy_set_header X-Bfl-User $http_remote_user;",
			"rewrite ^/market-backend(/app-store/.*)$ $1 break;",
			"proxy_pass http://market-desktop.os-framework.svc.cluster.local:81;",
		} {
			if !strings.Contains(location, line) {
				t.Fatalf("missing Market identity or routing condition %q", line)
			}
		}
	}
}
