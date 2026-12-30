package systemcomponents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/yaml"
)

type sessionLookup struct{ dynamic.Interface }

func (l sessionLookup) GetClientFor(version, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	return l.Resource(schema.GroupVersionResource{Version: version, Resource: strings.ToLower(kind) + "s"}), kind != "Namespace", nil
}

// Model the objects owned by earlier Helm releases without accessing a live cluster.
func sessionObjects(upgrade bool) sessionLookup {
	meta := metav1.ObjectMeta{Namespace: "os-framework", Name: "olares-entry-release",
		Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"},
		Annotations: map[string]string{
			"meta.helm.sh/release-name":      "os-framework",
			"meta.helm.sh/release-namespace": "os-framework",
			"access.olares.io/installation":  "install",
		}}
	objects := []runtime.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-app-access", UID: "install"}},
		&corev1.ConfigMap{ObjectMeta: meta, Data: map[string]string{"receiverImage": "test/app-service:local"}},
	}
	if upgrade {
		meta.Name = "authelia-secrets"
		data := map[string][]byte{}
		for _, key := range []string{"jwt_secret", "session_secret", "hmac_secret", "encryption_key", "redis_password", "pg_password", "nats_password", "probe_secret"} {
			data[key] = []byte("fixture")
		}
		objects = append(objects, &corev1.Secret{ObjectMeta: meta, Data: data})
	}
	return sessionLookup{fake.NewSimpleDynamicClient(scheme.Scheme, objects...)}
}

// build/package.sh puts these templates in the same os-framework release.
func TestSessionChart(t *testing.T) {
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "os-framework", Version: "1.0.0"}}
	for _, file := range []string{
		"headscale/headscale.yaml",
		"vault/vault_server_deploy.yaml",
		"vault/vault_server_identity.yaml",
		"vault/vault_server_network_policy.yaml",
		"notifications/notification_deploy.yaml",
		"authelia/auth_backend_deploy.yaml",
		"authelia/auth_backend_identity.yaml",
	} {
		b, err := os.ReadFile(filepath.Join("../../../framework", filepath.Dir(file), ".olares/config/cluster/deploy", filepath.Base(file)))
		if err != nil {
			t.Fatal(err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: "templates/" + filepath.Base(file), Data: b})
	}
	defaults, err := os.ReadFile("../../../build/base-package/wizard/config/os-chart-template/values.yaml")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		upgrade bool
	}{
		{name: "defaults"},
		{name: "upgrade-with-saved-values", upgrade: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := map[string]any{"rootPath": "/data"}
			if err := yaml.Unmarshal(defaults, &values); err != nil {
				t.Fatal(err)
			}
			if tc.upgrade {
				// Helm may reuse values saved during a staged rollout.
				values["authNotificationMode"] = "legacy"
				values["vaultDeviceRegistration"] = false
				values["vaultDeviceCleanup"] = true
				values["vaultDeviceRevocation"] = false
				values["vaultHeadscale"] = false
				values["vaultDeletionImages"] = map[string]any{"server": "example/vault-server:stale"}
			}
			out, err := engine.RenderWithClientProvider(c, map[string]any{"Values": values, "Release": map[string]any{"Name": "os-framework", "Namespace": "os-framework", "IsUpgrade": tc.upgrade}}, sessionObjects(tc.upgrade))
			if err != nil {
				t.Fatal(err)
			}
			var deployment appsv1.Deployment
			for name, manifest := range out {
				for _, doc := range strings.Split(manifest, "\n---\n") {
					var obj map[string]any
					if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
						t.Fatalf("%s %v", name, err)
					}
					if strings.HasSuffix(name, "vault_server_deploy.yaml") && obj["kind"] == "Deployment" {
						if err := yaml.Unmarshal([]byte(doc), &deployment); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			vault := out["os-framework/templates/vault_server_deploy.yaml"]
			identity := out["os-framework/templates/vault_server_identity.yaml"]
			policy := out["os-framework/templates/vault_server_network_policy.yaml"]
			auth := out["os-framework/templates/auth_backend_deploy.yaml"]
			notifications := out["os-framework/templates/notification_deploy.yaml"]
			check := func(text, key string, n int) {
				t.Helper()
				if got := strings.Count(text, key); got != n {
					t.Errorf("%q found %d times, want %d", key, got, n)
				}
			}
			hs := out["os-framework/templates/headscale.yaml"]
			for _, old := range []string{"AUTHELIA_VAULT_REVOKE_URL", "AUTHELIA_VPN_REVOKE_URL", "AUTHELIA_VPN_ISSUE_URL"} {
				check(auth, old, 0)
			}
			check(auth, ":3199/internal/", 0)
			check(hs, "http://authelia-backend.os-framework.svc:9091/readyz", 1)
			check(hs, "tcpSocket:\n              port: authkey", 1)
			check(vault, "name: wait-for-headscale-wrapper", 0)
			check(hs, "HEADSCALE_LEGACY_API", 0)
			check(hs, "http://authelia-backend.os-framework.svc.cluster.local:9091/auth/token/verify", 1)
			check(hs, "name: headscale-vault-ingress", 1)
			check(hs, "names: [bfl-vault]", 1)
			check(hs, "ports: [9000]", 2)
			check(hs, "names: [headscale-dns-renderer]", 1)
			check(hs, "action: Deny", 1)
			check(policy, "names: [system-frontend]", 1)
			check(auth, "AUTHELIA_VPN_ENABLED\n          value: \"true\"", 1)

			check(vault, "name: vault-user-delete-cb", 0)
			check(vault, "example/vault-server:stale", 0)
			check(vault, "kind: NetworkPolicy", 0)
			check(vault, "kind: ClusterRole", 0)
			pod := deployment.Spec.Template.Spec
			if deployment.Name != "vault-server" {
				t.Fatal("missing Vault deployment")
			}
			if len(pod.InitContainers) != 1 || pod.InitContainers[0].Name != "init-container" {
				t.Fatal("Vault startup must wait only for PostgreSQL")
			}
			check(vault, "name: PL_VAULT_CLEANUP_MODE", 1)
			check(vault, "PL_VAULT_CLEANUP_MODE\n          value: deletions", 1)
			check(vault, "PL_VAULT_CLEANUP_SA_DIR", 1)
			check(identity, `verbs: ["get", "list", "watch"]`, 1)
			check(identity, "kind: ClusterRoleBinding", 2)
			check(identity, "name: bfl-vault", 3)
			check(vault, "PL_VAULT_DEVICE_SA_DIR", 1)
			check(identity, "resources: [\"tokenreviews\"]\n    verbs: [\"create\"]", 1)
			check(identity, "name: os-framework-vault-token-review", 3)
			check(vault, "PL_VAULT_REVOKE_AUDIENCE", 0)
			check(vault, "PL_VAULT_REVOKE_PORT\n          value: \"3199\"", 1)
			check(vault, "targetPort: vault-revoke", 1)
			check(policy, "name: vault-service-ingress", 1)
			check(policy, "names: [authelia-backend]", 1)
			check(policy, "ports: [3199]", 2)
			check(policy, "action: Deny", 1)
			check(auth, "automountServiceAccountToken: false", 0)
			check(auth, "AUTHELIA_VAULT_HOST\n          value: \"vault-server.os-framework.svc.cluster.local:3199\"", 1)
			check(auth, "vault-server.os-framework.svc.cluster.local:3199", 1)
			check(auth, "AUTHELIA_REVOKE_TOKEN_FILE", 0)
			check(auth, "vault-revoke", 0)
			check(auth, "audience: vault-server.os-framework.svc", 0)
			check(identity, "automountServiceAccountToken: false", 1)
			check(vault, "automountServiceAccountToken: false", 1)
			check(vault, "serviceAccountName: bfl-vault", 1)

			check(vault, "serviceAccountToken:", 2)
			check(vault, "audience: headscale-authkey-svc.os-network.svc", 1)
			check(vault, "expirationSeconds: 600", 1)
			check(vault, "http://headscale-authkey-svc.os-network.svc:9000", 1)
			check(vault, "mountPath: /var/run/secrets/olares/headscale", 1)
			check(vault, "name: vault-identity", 2)
			check(vault, "name: DEVICE_SERVICE_URL", 1)
			check(vault, "/var/run/secrets/olares/vault", 4)
			for _, container := range append(pod.InitContainers, pod.Containers...) {
				for _, mount := range container.VolumeMounts {
					if (mount.Name == "vault-identity" || mount.Name == "vault-headscale") && (container.Name != "vault-server" || !mount.ReadOnly) {
						t.Errorf("unexpected credential mount on %s", container.Name)
					}
				}
			}
			check(notifications, "value: \"os.users\"", 1)
			check(notifications, "value: \"os.groups.*\"", 1)
			check(auth, "name: \"auth.*\"\n        permission:\n          pub: allow\n          sub: deny", 1)
			check(notifications, "name: \"auth.*\"\n        permission:\n          pub: deny\n          sub: allow", 1)
			check(notifications, "value: \"os.auth.*\"", 1)
			check(notifications, "NATS_AUTH_ACCEPT_LEGACY", 0)
			check(auth, "NATS_SUBJECT_FOR_USERS", 0)
			check(auth, "value: \"os.users\"", 0)
			check(auth, "type: Recreate", 1)
			check(auth, "rollingUpdate: null", 1)
			check(auth, "serviceAccountName: authelia-backend", 1)
			check(auth, "serviceAccountName: os-internal", 0)
			check(out["os-framework/templates/auth_backend_identity.yaml"], "kind: ServiceAccount\nmetadata:", 1)
			check(auth, "name: wait-for-lldap", 1)
			check(auth, "path: /readyz", 1)
		})
	}
}

func TestSessionChartUserVaultRevocation(t *testing.T) {
	const dir = "../../../apps/.olares/config/user/helm-charts/system-apps/"
	b, err := os.ReadFile(dir + "templates/olares-app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := os.ReadFile(dir + "values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "system-apps", Version: "1.0.0"}}
	c.Templates = []*chart.File{{Name: "templates/olares-app.yaml", Data: b}}

	for _, upgrade := range []bool{false, true} {
		name := "install"
		if upgrade {
			name = "upgrade-with-saved-values"
		}
		t.Run(name, func(t *testing.T) {
			var values map[string]any
			if err := yaml.Unmarshal(defaults, &values); err != nil {
				t.Fatal(err)
			}
			if upgrade {
				values["vaultDeviceRevocation"] = false
				values["vaultHeadscale"] = false
			}
			out, err := engine.RenderWithClientProvider(c, map[string]any{"Values": values, "Release": map[string]any{"Namespace": "user-space-test", "IsUpgrade": upgrade}}, sessionObjects(upgrade))
			if err != nil {
				t.Fatal(err)
			}
			var deployment appsv1.Deployment
			for _, doc := range strings.Split(out["system-apps/templates/olares-app.yaml"], "\n---\n") {
				if !strings.Contains(doc, "kind: Deployment") {
					continue
				}
				if err := yaml.Unmarshal([]byte(doc), &deployment); err != nil {
					t.Fatal(err)
				}
				if deployment.Name == "olares-app-deployment" {
					break
				}
			}
			want := map[string]string{
				"AUTHELIA_DEVICE_API_ENABLED":    "true",
				"AUTHELIA_VAULT_REVOKE_ENABLED":  "true",
				"AUTHELIA_DEVICE_API_URL":        "http://authelia-backend.os-framework:9091",
				"AUTHELIA_VPN_ISSUE_ENABLED":     "true",
				"AUTHELIA_VPN_CLIENT_REVOKE_URL": "http://authelia-backend.os-framework:9091/internal/v1/vpn/clients/revoke",
			}
			got := make(map[string][]string)
			for _, container := range deployment.Spec.Template.Spec.Containers {
				if container.Name == "user-service" {
					for _, env := range container.Env {
						got[env.Name] = append(got[env.Name], env.Value)
					}
				}
			}
			for key, value := range want {
				if entries := got[key]; len(entries) != 1 || entries[0] != value {
					t.Errorf("user-service %s = %q, want exactly one %q", key, entries, value)
				}
			}
		})
	}
}
