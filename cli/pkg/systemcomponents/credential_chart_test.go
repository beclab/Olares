package systemcomponents

import (
	"bytes"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/yaml"
)

func credentialSecrets(t *testing.T, existing ...runtime.Object) map[string]corev1.Secret {
	t.Helper()
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "os-framework", Version: "1.0.0"}}
	for _, file := range []string{"integration/.olares/config/cluster/deploy/integration-native.yaml", "infisical/.olares/config/cluster/deploy/infisical_deploy.yaml"} {
		b, err := os.ReadFile("../../../framework/" + file)
		if err != nil {
			t.Fatal(err)
		}
		c.Templates = append(c.Templates, &chart.File{Name: "templates/" + file, Data: b})
	}
	out, err := engine.RenderWithClientProvider(c, map[string]any{"Values": map[string]any{}, "Release": map[string]any{"Name": "os-framework", "Namespace": "os-framework"}},
		sessionLookup{fake.NewSimpleDynamicClient(scheme.Scheme, existing...)})
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]corev1.Secret{}
	for name, manifest := range out {
		for _, doc := range strings.Split(manifest, "\n---\n") {
			var s corev1.Secret
			if err := yaml.Unmarshal([]byte(doc), &s); err != nil && strings.Contains(doc, "kind: Secret\n") {
				t.Fatalf("%s %v", name, err)
			}
			if s.Kind == "Secret" {
				secrets[s.Name] = s
			}
		}
	}
	return secrets
}

// Replacing either key makes every stored credential unreadable.
func TestCredentialKeys(t *testing.T) {
	first, second := credentialSecrets(t), credentialSecrets(t)
	for _, key := range []string{"master-1", "migration"} {
		a, b := first["integration-keys"].Data[key], second["integration-keys"].Data[key]
		// The service reads the file as base64.
		raw, err := base64.StdEncoding.DecodeString(string(a))
		if err != nil || len(raw) != 32 || bytes.Equal(a, b) {
			t.Errorf("%s is not a random 32 byte key", key)
		}
	}
	a, b := first["infisical-backend"].StringData["ENCRYPTION_KEY"], second["infisical-backend"].StringData["ENCRYPTION_KEY"]
	if len(a) != 32 || a == b {
		t.Error("new installs share the vault key")
	}

	keys := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "os-protected", Name: "integration-keys"},
		Data: map[string][]byte{"master-1": []byte("one"), "master-2": []byte("two"), "migration": []byte("old")}}
	vault := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "os-protected", Name: "infisical-backend"}, Data: map[string][]byte{}}
	for _, key := range []string{"ENCRYPTION_KEY", "JWT_AUTH_SECRET", "JWT_MFA_SECRET", "JWT_REFRESH_SECRET", "JWT_SERVICE_SECRET", "JWT_SIGNUP_SECRET", "SITE_URL", "SMTP_FROM_NAME", "SMTP_PORT", "SECRET_KEY"} {
		vault.Data[key] = []byte("installed")
	}
	upgraded := credentialSecrets(t, keys, vault)
	for key, want := range keys.Data {
		if got := upgraded["integration-keys"].Data[key]; !bytes.Equal(got, want) {
			t.Errorf("upgrade changed %s", key)
		}
	}
	if string(upgraded["infisical-backend"].Data["ENCRYPTION_KEY"]) != "installed" {
		t.Error("upgrade changed the vault key")
	}
}

// The settings chart is upgraded first. Until the other charts follow, the
// workloads of 1.12.8 read Users through this role.
func TestUpgradeKeepsTheRoleOfInstalledWorkloads(t *testing.T) {
	b, err := os.ReadFile("../../../build/base-package/wizard/config/settings/templates/system-serviceaccount.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "name: tapr-images-role\n") {
		t.Error("tapr-images-role is removed before its users are replaced")
	}
}
