package upgrade

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBundledL4ProxyImageUsesReleaseArtifact(t *testing.T) {
	dir := t.TempDir()
	const fallback = "beclab/l4-bfl-proxy:legacy"
	if got, err := bundledL4ProxyImage(dir, fallback); err != nil || got != fallback {
		t.Fatalf("older bundle image = %q, err = %v", got, err)
	}
	launcher := filepath.Join(dir, "wizard", "config", "launcher")
	if err := os.MkdirAll(launcher, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		image string
		valid bool
	}{
		{"beclab/l4-bfl-proxy:uniauth-http-mesh-abc123", true},
		{"beclab/l4-bfl-proxy@sha256:" + strings.Repeat("c", 64), true},
		{"beclab/l4-bfl-proxy:latest", false},
		{"beclab/other-proxy:valid", false},
		{"beclab/l4-bfl-proxy:v1;bad", false},
	} {
		t.Run(tc.image, func(t *testing.T) {
			path := filepath.Join(launcher, "l4-proxy-release.yaml")
			if err := os.WriteFile(path, []byte("output:\n  containers:\n    - name: "+tc.image+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := bundledL4ProxyImage(dir, fallback)
			if tc.valid && (err != nil || got != tc.image) || !tc.valid && err == nil {
				t.Fatalf("bundled image %q: got %q, err %v", tc.image, got, err)
			}
		})
	}
}

func TestL4UpgradeOnlyUpdatesProxyImage(t *testing.T) {
	original := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: l4ProxyDeploymentName, Namespace: l4ProxyNamespace, ResourceVersion: "7"},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{Containers: []corev1.Container{
				{Name: "other", Image: "keep"},
				{Name: "proxy", Image: "old", Args: []string{"--keep-args"}},
			}},
		}},
	}
	kube := fake.NewSimpleClientset(original)
	deployments := kube.AppsV1().Deployments(l4ProxyNamespace)
	const image = "beclab/l4-bfl-proxy:candidate"
	if err := updateL4ProxyImage(t.Context(), deployments, image); err != nil {
		t.Fatal(err)
	}
	got, err := deployments.Get(t.Context(), l4ProxyDeploymentName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	containers := got.Spec.Template.Spec.Containers
	if containers[0].Image != "keep" || containers[1].Image != image || containers[1].Args[0] != "--keep-args" {
		t.Fatalf("unrelated container configuration changed: %+v", containers)
	}
	kube.ClearActions()
	if err := updateL4ProxyImage(t.Context(), deployments, image); err != nil || len(kube.Actions()) != 1 {
		t.Fatalf("matching image should require only a read: %v, %v", err, kube.Actions())
	}
}
