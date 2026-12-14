package security

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	syaml "sigs.k8s.io/yaml"
)

func TestDesktopFilesStagesNativeAndLegacy(t *testing.T) {
	const templates = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/"
	for _, direct := range []bool{true, false} {
		inventory := `{"directAuth":false}`
		if direct {
			inventory = `{"directAuth":true}`
		}
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "olares-framework-policy", Namespace: "os-framework"}, Data: map[string]string{"inventory": inventory}}
		scheme := runtime.NewScheme()
		require.NoError(t, corev1.AddToScheme(scheme))
		cluster := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, cm)}
		values := map[string]any{"bfl": map[string]any{"username": "alice"}, "userspace": map[string]any{"appCache": "/cache", "appData": "/app", "userData": "/user"}}
		resources, err := renderMeshWithCluster(t, "system-apps", "user-space-alice", true, values, cluster, templates+"olares-app.yaml", templates+"files-provider.yaml", templates+"seafile-provider.yaml")
		require.NoError(t, err)
		require.Equal(t, !direct, resources["Service/files"] != nil)
		require.Equal(t, !direct, resources["Service/seafile"] != nil)
		raw, err := syaml.Marshal(resources["Deployment/olares-app-deployment"])
		require.NoError(t, err)
		var deploy appsv1.Deployment
		require.NoError(t, syaml.Unmarshal(raw, &deploy))
		var init corev1.Container
		for _, c := range deploy.Spec.Template.Spec.InitContainers {
			if c.Name == "olares-app-init" {
				init = c
			}
		}
		require.NotEmpty(t, init.Command)
		const location = "location /api {\n proxy_pass http://files:28080;\n proxy_set_header X-Forwarded-Host $http_host;\n proxy_set_header Host $host;\n}\n"
		const seahub = "location /seahub/ {\n proxy_pass http://seafile/;\n proxy_set_header X-Forwarded-Host $host;\n}\n"
		source, dest := t.TempDir(), t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(source, "nginxs"), 0755))
		monitoring := func(upstream string) string {
			return "upstream " + upstream + " {\n server monitoring:28080;\n}\n" +
				"location /kapis {\n proxy_pass http://" + upstream + ";\n}\n"
		}
		for name, conf := range map[string]string{
			"market": marketProvider, "vault": "location /server {\n proxy_pass http://vault:28080;\n}\n", "dashboard-control-hub": controlMiddleware + monitoring("SettingsServer"),
			"settings": settingsBackup + monitoring("SettingsServer_Monitoring") + strings.Repeat(location, 2), "share": strings.Repeat(location, 3), "files": strings.Repeat(location, 13) + seahub, "desktop": monitoring("DesktopMonitoringServer") + seahub,
		} {
			require.NoError(t, os.WriteFile(filepath.Join(source, "nginxs", name+".conf"), []byte(conf), 0644))
		}
		args := append([]string(nil), init.Command...)
		args[len(args)-1] = dest
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = source
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, string(output))
		for _, site := range []string{"desktop", "settings", "dashboard-control-hub"} {
			file, err := os.ReadFile(filepath.Join(dest, "nginxs", site+".conf"))
			require.NoError(t, err)
			require.Equal(t, !direct, strings.Contains(string(file), "server monitoring:28080;"))
			require.Equal(t, direct, strings.Contains(string(file), "proxy_pass http://127.0.0.1:3010/monitoring$request_uri;"))
		}
		for site, entry := range map[string]string{"settings": "settings", "files": "private", "share": "share", "desktop": "desktop"} {
			file, err := os.ReadFile(filepath.Join(dest, "nginxs", site+".conf"))
			require.NoError(t, err)
			conf := string(file)
			if !direct {
				if site != "desktop" {
					require.Contains(t, conf, "http://files:28080;")
				}
				if site == "desktop" || site == "files" {
					require.Contains(t, conf, seahub)
				}
				continue
			}
			require.NotContains(t, conf, "http://files:28080")
			require.NotContains(t, conf, "http://seafile/;")
			require.Contains(t, conf, "proxy_pass http://files-desktop.os-framework:8189;")
			require.Contains(t, conf, "proxy_set_header X-Olares-Files-Entry "+entry+";")
			require.Contains(t, conf, "proxy_set_header X-Bfl-User \"\";")
			require.Contains(t, conf, "proxy_set_header l5d-require-id files-server.os-framework.serviceaccount.identity.os-mesh.cluster.local;")
			require.Contains(t, conf, "if ($http_l5d_client_id !=")
			require.Equal(t, entry != "share", strings.Contains(conf, "if ($http_remote_user != \"alice\")"))
			require.NotContains(t, conf, "proxy_set_header Host $host;")
		}
	}
}

func TestDesktopCredentialRolesBindOnlyTheirTenant(t *testing.T) {
	const template = "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/integration-tenant-credentials.yaml"
	for _, tenant := range []string{"alice", "bob"} {
		ns := "user-space-" + tenant
		scheme := runtime.NewScheme()
		require.NoError(t, corev1.AddToScheme(scheme))
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "olares-framework-policy", Namespace: "os-framework"}, Data: map[string]string{"inventory": `{"directAuth":true}`}}
		objects, err := renderMeshWithCluster(t, "system-apps", ns, false, map[string]any{"bfl": map[string]any{"username": tenant}}, activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, cm)}, template, filepath.Join(filepath.Dir(template), "files-share-access.yaml"))
		require.NoError(t, err)
		share := tenant + ":files-frontend-domain-share"
		require.Equal(t, []any{map[string]any{"kind": "User", "apiGroup": "rbac.authorization.k8s.io", "name": tenant}}, objects["ClusterRoleBinding/user:"+share]["subjects"])
		require.Equal(t, []any{"/api/*", "/upload/*", "/videos/*"}, objects["ClusterRole/"+share]["rules"].([]any)[0].(map[string]any)["nonResourceURLs"])
		require.Equal(t, false, objects["ServiceAccount/backup-password-reader"]["automountServiceAccountToken"])
		for op, sa := range map[string]string{"backup-password": "backup-password-reader", "space-account": "bytetrade-controller"} {
			name := "integration:" + tenant + ":" + op
			require.Equal(t, []any{map[string]any{"verbs": []any{"post"}, "nonResourceURLs": []any{"/olares/integration/native/tenant/" + tenant + "/" + op}}}, objects["ClusterRole/"+name]["rules"])
			require.Equal(t, []any{map[string]any{"kind": "ServiceAccount", "namespace": ns, "name": sa}}, objects["ClusterRoleBinding/"+name]["subjects"])
		}
		require.Equal(t, []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"serviceaccounts/token"}, "resourceNames": []any{"backup-password-reader"}, "verbs": []any{"create"}}}, objects["Role/backup-password-token"]["rules"])
	}
}
