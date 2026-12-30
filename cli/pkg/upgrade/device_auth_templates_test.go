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
		{"notifications", "os-framework", "framework/notifications/.olares/config/cluster/deploy/notification_deploy.yaml"},
		{"lldap", "os-platform", "platform/tapr/.olares/config/cluster/deploy/lldap-deployment.yaml"},
	} {
		template, err := os.ReadFile("../../../" + tc.path)
		require.NoError(t, err)
		for _, mode := range []string{"install", "upgrade", "repeat"} {
			if tc.name != "lldap" && mode == "repeat" {
				continue
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				chart := t.TempDir()
				require.NoError(t, os.Mkdir(filepath.Join(chart, "templates"), 0755))
				require.NoError(t, os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte("apiVersion: v2\nname: test\nversion: 0.1.0\n"), 0600))
				src := string(template)
				if tc.name == "authelia" && mode == "upgrade" {
					// Offline Helm cannot look up the existing release-owned Secret.
					src = strings.Replace(src, `lookup "v1" "Secret" .Release.Namespace "authelia-secrets"`, `.Values.live`, 1)
					require.NoError(t, os.WriteFile(filepath.Join(chart, "values.yaml"), []byte(`live:
  metadata:
    labels: {app.kubernetes.io/managed-by: Helm}
    annotations: {meta.helm.sh/release-name: test, meta.helm.sh/release-namespace: os-framework}
  data:
    jwt_secret: Zml4dHVyZQ==
    session_secret: Zml4dHVyZQ==
    hmac_secret: Zml4dHVyZQ==
    encryption_key: Zml4dHVyZQ==
    redis_password: Zml4dHVyZQ==
    pg_password: Zml4dHVyZQ==
    nats_password: Zml4dHVyZQ==
    probe_secret: Zml4dHVyZQ==
`), 0600))
				}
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
				if tc.name != "lldap" {
					require.Contains(t, yaml, "appNamespace: os\n  middleware: nats")
					require.Equal(t, 1, strings.Count(yaml, `name: "auth.*"`))
					require.NotContains(t, yaml, `name: "os.auth.*"`)
					require.NotContains(t, yaml, "NATS_AUTH_ACCEPT_LEGACY")
					if tc.name == "authelia" {
						require.Contains(t, yaml, "user: os-authelia\n")
						require.NotContains(t, yaml, "NATS_SUBJECT_FOR_USERS")
						require.Contains(t, yaml, `name: "auth.*"`+"\n        permission:\n          pub: allow\n          sub: deny")
						require.Contains(t, yaml, "NATS_SUBJECT_FOR_GROUPS")
					} else {
						require.Contains(t, yaml, "user: notification-server\n")
						require.Contains(t, yaml, `name: "auth.*"`+"\n        permission:\n          pub: deny\n          sub: allow")
						for name, subject := range map[string]string{"SYSTEM_AUTH": "os.auth.*", "SYSTEM_USERS": "os.users", "DEVICE_INVENTORY": "os.device.inventory.*"} {
							key := "name: NATS_SUBJECT_" + name + "\n"
							require.Equal(t, 1, strings.Count(yaml, key))
							require.Contains(t, yaml, key+`          value: "`+subject+`"`)
						}
					}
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
	for _, name := range []string{"appservice_deploy.yaml", "appservice_runtime.yaml"} {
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
			require.NotContains(t, manifest, "cluster-admin")
			require.Contains(t, manifest, "kind: ServiceAccount\nmetadata:\n  name: app-service\n  namespace: os-framework")
			require.Contains(t, manifest, "kind: ClusterRoleBinding\nmetadata: {name: olares-app-service-runtime}\n")
			require.Contains(t, manifest, "roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: olares-app-service-runtime}\nsubjects:\n  - {kind: ServiceAccount, name: app-service, namespace: os-framework}")
			require.Contains(t, manifest, "serviceAccountName: app-service\n")
			require.Contains(t, manifest, "serviceAccountName: os-internal\n")
		})
	}
}
