package access

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/internal/meshtest"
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
	lookup := meshtest.Lookup(t, meshtest.Entry("beclab/l4-bfl-proxy@sha256:"+strings.Repeat("a", 64)))
	files, err := engine.RenderWithClientProvider(ch, map[string]any{"Values": map[string]any{"rootPath": "/data", "userspace": map[string]any{}, "bfl": map[string]any{"username": "alice"}}, "Release": map[string]any{"Namespace": "user-space-alice"}}, lookup)
	require.NoError(t, err)
	var init core.Container
	var config core.ConfigMap
	var deny bool
	for _, doc := range releaseutil.SplitManifests(files["desktop/templates/app.yaml"]) {
		var obj struct {
			Kind     string
			Metadata struct{ Name string }
		}
		require.NoError(t, yaml.Unmarshal([]byte(doc), &obj))
		if obj.Kind == "ConfigMap" && obj.Metadata.Name == "olares-app-nginx-config" {
			require.NoError(t, yaml.Unmarshal([]byte(doc), &config))
		}
		if obj.Kind == "HTTPRouteFilter" && obj.Metadata.Name == "settings-deny" {
			var filter struct {
				Spec struct{ DirectResponse struct{ StatusCode int } }
			}
			require.NoError(t, yaml.Unmarshal([]byte(doc), &filter))
			require.Equal(t, 404, filter.Spec.DirectResponse.StatusCode)
			deny = true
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
					for _, mount := range c.VolumeMounts {
						require.NotEqual(t, "settings-owner.inc", mount.SubPath)
						if mount.Name == "olares-app-nginx-config" {
							var projected bool
							for _, vol := range deploy.Spec.Template.Spec.Volumes {
								if vol.Name != mount.Name {
									continue
								}
								require.NotNil(t, vol.ConfigMap)
								for _, item := range vol.ConfigMap.Items {
									projected = projected || item.Path == mount.SubPath && item.Key == mount.SubPath
								}
							}
							require.True(t, projected, "missing subPath %s", mount.SubPath)
						}
					}
				}
			}
		}
	}
	require.True(t, deny)
	require.Len(t, init.Command, 5)
	require.Equal(t, "/www", init.Command[4])
	require.NotEmpty(t, config.Data["nginx.conf"])
	require.NotContains(t, config.Data, "settings-owner.inc")
	require.NotContains(t, config.Data["nginx.conf"], "$settings_")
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
	for _, forbidden := range []string{"settings-owner.inc", "InfisicalServer", "infisical-service", "vault-server", "infisical-sa.", "bfl-vault."} {
		require.NotContains(t, out, forbidden)
	}
	for _, path := range []string{"/admin/permission/", "/admin/secret/", "/vault"} {
		require.NotContains(t, out, "location ^~ "+path)
		require.NotContains(t, out, "location "+path)
	}
	require.Contains(t, out, "location ^~ /apis/backup { return 403; }")
	require.Contains(t, out, "http://127.0.0.1:3010/monitoring$request_uri")
	require.Contains(t, out, "http://127.0.0.1:3010;")
}
