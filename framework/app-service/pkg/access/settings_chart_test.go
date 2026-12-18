package access

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// Run the release init command against the upstreams owned by the frontend
// image. Repeated edits to settings.conf must preserve earlier replacements.
func TestSettingsNativeRoutes(t *testing.T) {
	data, err := os.ReadFile("../../../../apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml")
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "desktop"}, Templates: []*chart.File{{Name: "templates/app.yaml", Data: data}}}
	files, err := engine.Render(ch, map[string]any{"Values": map[string]any{"rootPath": "/data", "userspace": map[string]any{}, "bfl": map[string]any{"username": "alice"}}, "Release": map[string]any{"Namespace": "user-space-alice"}})
	require.NoError(t, err)
	var init core.Container
	var config core.ConfigMap
	for _, doc := range releaseutil.SplitManifests(files["desktop/templates/app.yaml"]) {
		var obj struct {
			Kind     string
			Metadata struct{ Name string }
		}
		require.NoError(t, yaml.Unmarshal([]byte(doc), &obj))
		if obj.Kind == "ConfigMap" && obj.Metadata.Name == "olares-app-nginx-config" {
			require.NoError(t, yaml.Unmarshal([]byte(doc), &config))
		}
		if obj.Kind == "Deployment" && obj.Metadata.Name == "olares-app-deployment" {
			var deploy apps.Deployment
			require.NoError(t, yaml.Unmarshal([]byte(doc), &deploy))
			for _, c := range deploy.Spec.Template.Spec.InitContainers {
				if c.Name == "olares-app-init" {
					init = c
				}
			}
			for _, c := range deploy.Spec.Template.Spec.Containers {
				if c.Name == "olares-app" {
					require.Contains(t, c.VolumeMounts, core.VolumeMount{Name: "olares-app-nginx-config", MountPath: "/etc/nginx/settings-owner.inc", SubPath: "settings-owner.inc"})
				}
			}
		}
	}
	require.Len(t, init.Command, 5)
	require.Equal(t, "/www", init.Command[4])
	require.Contains(t, config.Data["nginx.conf"], "~^GET:/vault/trust_device/alice$ 1;")
	require.Contains(t, config.Data["nginx.conf"], "~^GET:/admin/permission/")
	require.Contains(t, config.Data["nginx.conf"], "~^(GET|POST|PUT|DELETE):/admin/secret/")
	owner := config.Data["settings-owner.inc"]
	for _, rule := range []string{`if ($http_remote_user != "alice") { return 403; }`, "if ($http_l5d_client_id != ", "if ($settings_allowed = 0)", "if ($settings_json = 0)", "proxy_pass_request_headers off;", `proxy_set_header X-Bfl-User "alice";`} {
		require.Contains(t, owner, rule)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "nginxs")
	require.NoError(t, os.Mkdir(dir, 0700))
	write := func(site, body string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(dir, site+".conf"), []byte(body), 0600))
	}
	upstream := func(name, target string) string { return "upstream " + name + " {\n server " + target + ":28080;\n}\n" }
	route := func(path, host string) string {
		return "location " + path + " {\n proxy_pass http://" + host + ";\n}\n"
	}
	monitor := func(name string) string { return upstream(name, "monitoring") + route("/kapis", name) }
	filesRoute := route("/api", "files:28080")
	hub := route("/seahub/", "seafile/")
	write("desktop", monitor("DesktopMonitoringServer")+hub)
	// Shared platform providers still use port 28080.
	write("platform", route("/files", "files-provider-svc.os-framework:28080"))
	write("files", strings.Repeat(filesRoute, 13)+hub)
	write("share", strings.Repeat(filesRoute, 3))
	write("vault", route("/server", "vault:28080"))
	write("market", upstream("AppstoreBackendServer", "market")+route("/app-store/", "AppstoreBackendServer"))
	write("dashboard-control-hub", monitor("SettingsServer")+upstream("Middleware", "middleware")+route("/middleware", "Middleware"))
	settings := monitor("SettingsServer_Monitoring") + upstream("BackupServer", "backup") + route("/apis/backup", "BackupServer") +
		upstream("InfisicalServer", "infisical") + "location ^~ /admin/ {\n" + route("^~ /admin/permission/", "InfisicalServer") + route("^~ /admin/secret/", "InfisicalServer") + "return 404;\n}\n" +
		route("/vault", "vault:28080") + strings.Repeat(filesRoute, 2) + route("/api/device/vault", "127.0.0.1:3010")
	stage := func(input string) (string, error) {
		write("settings", input)
		dest := t.TempDir()
		cmd := exec.CommandContext(t.Context(), init.Command[0], append(init.Command[1:4:4], dest)...)
		cmd.Dir = root
		log, err := cmd.CombinedOutput()
		if err != nil {
			return string(log), err
		}
		b, err := os.ReadFile(filepath.Join(dest, "nginxs/settings.conf"))
		return string(b), err
	}
	for _, bad := range []string{strings.Replace(settings, "/admin/secret/", "/admin/other/", 1), settings + route("/unexpected", "vault:28080")} {
		_, err = stage(bad)
		require.Error(t, err)
	}
	out, err := stage(settings)
	require.NoError(t, err, out)
	require.NotContains(t, out, ":28080")
	require.Equal(t, 3, strings.Count(out, "include /etc/nginx/settings-owner.inc;"))
	require.Equal(t, 2, strings.Count(out, "proxy_pass http://infisical-service.os-protected.svc.cluster.local:8080;"))
	require.Contains(t, out, "proxy_pass http://vault-server.os-framework.svc.cluster.local:3010;")
	require.Equal(t, 2, strings.Count(out, "l5d-require-id infisical-sa.os-protected.serviceaccount.identity.os-mesh.cluster.local;"))
	require.Contains(t, out, "l5d-require-id bfl-vault.os-framework.serviceaccount.identity.os-mesh.cluster.local;")
	require.Contains(t, out, "location ^~ /apis/backup { return 403; }")
	require.Contains(t, out, "http://127.0.0.1:3010/monitoring$request_uri")
	require.Contains(t, out, "http://127.0.0.1:3010;")
}
