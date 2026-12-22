package upgrade

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeviceAuthTemplates(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is required to render the authentication charts")
	}
	for _, tc := range []struct{ name, namespace, path string }{
		{"authelia", "os-framework", "framework/authelia/.olares/config/cluster/deploy/auth_backend_deploy.yaml"},
		{"lldap", "os-platform", "platform/tapr/.olares/config/cluster/deploy/lldap-deployment.yaml"},
	} {
		template, err := os.ReadFile("../../../" + tc.path)
		require.NoError(t, err)
		for _, mode := range []string{"install", "upgrade", "repeat"} {
			if tc.name == "authelia" && mode == "repeat" {
				continue
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				chart := t.TempDir()
				require.NoError(t, os.Mkdir(filepath.Join(chart, "templates"), 0755))
				require.NoError(t, os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("apiVersion: v2\nname: test\nversion: 0.1.0\n"), 0600))
				src := string(template)
				if mode == "repeat" {
					// Simulate lookup after the post-upgrade task has updated the live Deployment.
					src = strings.Replace(src, `lookup "apps/v1" "Deployment" $namespace "lldap"`, `.Values.live`, 1)
					require.NoError(t, os.WriteFile(filepath.Join(chart, "values.yaml"), []byte(`live:
  spec:
    template:
      spec:
        containers:
          - name: lldap
            env:
              - name: LLDAP_DISABLE_LEGACY_TOKEN_LIST
                value: "true"
              - name: LLDAP_AUTHELIA_SERVICE_ACCOUNT_ONLY
                value: "true"
`), 0600))
				}
				require.NoError(t, os.WriteFile(filepath.Join(chart, "templates", "deployment.yaml"), []byte(src), 0600))
				args := []string{"template", "test", chart, "--namespace", tc.namespace, "--set", "rootPath=/test"}
				if mode != "install" {
					args = append(args, "--is-upgrade")
				}
				out, err := exec.Command(helm, args...).CombinedOutput()
				require.NoError(t, err, string(out))
				yaml := string(out)
				if tc.name == "authelia" {
					require.NotContains(t, yaml, "NATS_SUBJECT_FOR_USERS")
					require.Contains(t, yaml, `name: "auth.*"`+"\n        permission:\n          pub: allow\n          sub: deny")
					require.Contains(t, yaml, "NATS_SUBJECT_FOR_GROUPS")
					return
				}
				require.NotContains(t, yaml, "LLDAP_CLEAR_LEGACY_TOKEN_PLAINTEXT")
				require.Contains(t, yaml, "path: /health")
				for _, name := range []string{"LLDAP_USER_CRD_PROJECTION_ENABLED", "LLDAP_PASSWORD_UPDATE_ONLY", "LLDAP_DISABLE_LEGACY_TOKEN_LIST", "LLDAP_AUTHELIA_SERVICE_ACCOUNT_ONLY"} {
					if mode == "upgrade" && (name == "LLDAP_DISABLE_LEGACY_TOKEN_LIST" || name == "LLDAP_AUTHELIA_SERVICE_ACCOUNT_ONLY") {
						require.NotContains(t, yaml, name)
					} else {
						require.Equal(t, 1, strings.Count(yaml, "name: "+name+"\n              value: \"true\""), name)
					}
				}
			})
		}
	}
}

func TestAppServiceIdentityTemplates(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is required to render the app-service chart")
	}
	chart := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(chart, "templates"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("apiVersion: v2\nname: test\nversion: 0.1.0\n"), 0600))
	for _, name := range []string{"appservice_deploy.yaml", "appservice_identity.yaml"} {
		src, err := os.ReadFile("../../../framework/app-service/.olares/config/cluster/deploy/" + name)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(chart, "templates", name), src, 0600))
	}
	for _, mode := range []string{"install", "upgrade"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"template", "test", chart, "--namespace", "os-framework", "--set", "rootPath=/test"}
			if mode == "upgrade" {
				args = append(args, "--is-upgrade")
			}
			out, err := exec.Command(helm, args...).CombinedOutput()
			require.NoError(t, err, string(out))
			manifest := string(out)
			require.NotContains(t, manifest, "app-service-runtime")
			require.Contains(t, manifest, "kind: ServiceAccount\nmetadata:\n  name: app-service\n  namespace: os-framework")
			require.Contains(t, manifest, "kind: ClusterRoleBinding\nmetadata:\n  name: os-framework:app-service\n")
			require.Contains(t, manifest, "kind: ClusterRole\n  name: cluster-admin\nsubjects:\n  - kind: ServiceAccount\n    name: app-service\n    namespace: os-framework")
			require.Contains(t, manifest, "serviceAccountName: app-service\n")
			require.Contains(t, manifest, "serviceAccountName: os-internal\n")
		})
	}
}
