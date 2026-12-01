package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

func TestPackagedLauncherRendersReleaseL4ProxyImage(t *testing.T) {
	dist := t.TempDir()
	manager := NewManager("../../../..", dist)
	if err := manager.packageLauncher(); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(dist, "wizard", "config", "launcher")
	imageManifest := filepath.Join(launcher, "l4-proxy-release.yaml")
	fixture := "beclab/l4-bfl-proxy@sha256:" + strings.Repeat("a", 64)
	for _, candidate := range []struct {
		image string
		valid bool
	}{{fixture, true}, {"beclab/l4-bfl-proxy:candidate", true}, {"beclab/l4-bfl-proxy:latest", false}} {
		if err := os.WriteFile(imageManifest, []byte("output:\n  containers:\n    - name: "+candidate.image+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		ch, err := loader.Load(launcher)
		if err != nil {
			t.Fatal(err)
		}
		for _, staleMeshValue := range []bool{false, true} {
			values, err := chartutil.ToRenderValues(ch, map[string]any{
				"fullHTTPMesh": staleMeshValue,
				"bfl":          map[string]any{"username": "alice"},
				"rootPath":     "/olares", "cluster": map[string]any{"arch": "amd64"},
			}, chartutil.ReleaseOptions{Name: "launcher-alice", Namespace: "user-space-alice"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := engine.Render(ch, values)
			if !candidate.valid {
				if err == nil || !strings.Contains(err.Error(), "invalid L4 image") {
					t.Fatalf("mutable L4 image accepted: %v", err)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			got := out[ch.Name()+"/templates/bfl_deploy.yaml"]
			if !strings.Contains(got, "name: L4_PROXY_IMAGE\n          value: \""+candidate.image+"\"") {
				t.Fatalf("candidate image not rendered (legacy mesh value=%t): %q", staleMeshValue, candidate.image)
			}
		}
	}
}
