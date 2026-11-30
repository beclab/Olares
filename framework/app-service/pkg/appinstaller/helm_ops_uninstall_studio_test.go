package appinstaller

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	userspacev1 "github.com/beclab/Olares/framework/app-service/pkg/users/userspace/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPrepareStudioAssetsCleanup(t *testing.T) {
	const appName = "videofasth3studio"
	const namespace = appName + "-shared"
	t.Setenv(userspacev1.OlaresRootPath, "/custom-olares")
	wantPath := filepath.Join("/custom-olares", "rootfs", "Common", "Studio", appName)
	for _, tt := range []struct {
		name       string
		deleteData bool
		shared     bool
		volumeName string
		path       string
		pending    bool
		want       bool
	}{
		{name: "checked", deleteData: true, shared: true, volumeName: "studio-files", path: wantPath, want: true},
		{name: "unchecked", shared: true, volumeName: "studio-files", path: wantPath},
		{name: "per-user app", deleteData: true, volumeName: "studio-files", path: wantPath},
		{name: "shared models", deleteData: true, shared: true, volumeName: "app-common", path: "/custom-olares/rootfs/Common"},
		{name: "other app path", deleteData: true, shared: true, volumeName: "studio-files", path: wantPath + "other"},
		{name: "retry after Helm removal", deleteData: true, shared: true, pending: true, want: true},
		{name: "unchecked after a failed wipe", shared: true, pending: true},
		{name: "no deployment", deleteData: true, shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}
			if tt.pending {
				ns.Annotations = map[string]string{studioAssetsCleanupAnnotation: "true"}
			}
			objects := []runtime.Object{ns}
			if tt.volumeName != "" {
				objects = append(objects, &appsv1.Deployment{
					ObjectMeta: metav1.ObjectMeta{Name: appName, Namespace: namespace},
					Spec: appsv1.DeploymentSpec{
						Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Volumes: []corev1.Volume{{
							Name:         tt.volumeName,
							VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: tt.path}},
						}}}},
					},
				})
			}
			client := fake.NewClientset(objects...)

			app := &appcfg.ApplicationConfig{AppName: appName, Namespace: namespace, Shared: tt.shared}
			got, err := prepareStudioAssetsCleanup(t.Context(), client, app, tt.deleteData)
			if err != nil || got != tt.want {
				t.Fatalf("prepareStudioAssetsCleanup = %v, %v, want %v, nil", got, err, tt.want)
			}
			ns, err = client.CoreV1().Namespaces().Get(t.Context(), namespace, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if pending := ns.Annotations[studioAssetsCleanupAnnotation] == "true"; pending != (tt.want || tt.pending) {
				t.Fatalf("pending cleanup = %v", pending)
			}
		})
	}
}

func TestRemoveStudioAssets(t *testing.T) {
	const app = "videofasth3studio"
	common := t.TempDir()
	studio := filepath.Join(common, "Studio")
	for _, name := range []string{
		"Studio/" + app + "/.users/alice/Private/uploads/input.png",
		"Studio/" + app + "/.users/bob/Project/outputs/result.mp4",
		"Studio/" + app + "/keep.txt",
		"Studio/imagemossimage/.users/alice/Private/outputs/result.png",
		"comfyui/model/keep.safetensors",
	} {
		file := filepath.Join(common, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("fixture"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../../imagemossimage", filepath.Join(studio, app, ".users", "link")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := removeStudioAssets(studio, app); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(studio, app, ".users")); !os.IsNotExist(err) {
		t.Fatalf(".users still exists or could not be checked: %v", err)
	}
	for _, name := range []string{
		"Studio/" + app + "/keep.txt",
		"Studio/imagemossimage/.users/alice/Private/outputs/result.png",
		"comfyui/model/keep.safetensors",
	} {
		if _, err := os.Stat(filepath.Join(common, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("imagemossimage", filepath.Join(studio, "otherstudio")); err != nil {
		t.Fatal(err)
	}
	if err := removeStudioAssets(studio, "otherstudio"); err == nil {
		t.Fatal("cleanup followed an app directory symlink")
	}
	if _, err := os.Stat(filepath.Join(studio, "imagemossimage", ".users")); err != nil {
		t.Fatal(err)
	}
}
