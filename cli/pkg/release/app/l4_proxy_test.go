package app

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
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

func TestPackagedLauncherEnrollsBeforeCreatingWorkloads(t *testing.T) {
	dist := t.TempDir()
	if err := NewManager("../../../..", dist).packageLauncher(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dist, "wizard/config/launcher")
	full, err := loader.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	bootstrap, err := loader.Load(filepath.Join(root, "charts", "launcher-policy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"alice", "bob"} {
		ns := "user-space-" + tenant
		release := chartutil.ReleaseOptions{Name: "launcher-" + tenant, Namespace: ns}
		render := func(ch *chart.Chart, values map[string]any) map[string]any {
			t.Helper()
			opts, err := chartutil.ToRenderValues(ch, values, release, nil)
			if err != nil {
				t.Fatal(err)
			}
			rendered, err := engine.Render(ch, opts)
			if err != nil {
				t.Fatal(err)
			}
			bindings := map[string]any{}
			for file, raw := range rendered {
				if strings.HasSuffix(file, "NOTES.txt") {
					continue
				}
				dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(raw), 4096)
				for {
					var obj unstructured.Unstructured
					err := dec.Decode(&obj)
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if len(obj.Object) == 0 {
						continue
					}
					if strings.HasPrefix(obj.GetAPIVersion(), "policy.linkerd.io/") || obj.GetKind() == "HTTPRoute" || obj.GetKind() == "NetworkPolicy" {
						t.Fatalf("unexpected Helm policy in %s: %s", file, obj.GetKind())
					}
					if obj.GetKind() == "RoleBinding" && obj.GetName() == "olares-mesh-launcher-"+tenant {
						target := obj.GetNamespace()
						if _, exists := bindings[target]; exists {
							t.Fatalf("duplicate enrollment in %s", target)
						}
						bindings[target] = obj.Object
					} else if ch == bootstrap {
						t.Fatalf("unexpected %s in enrollment revision", obj.GetKind())
					}
				}
			}
			return bindings
		}
		first := render(bootstrap, nil)
		final := render(full, map[string]any{"bfl": map[string]any{"username": tenant}, "rootPath": "/olares", "cluster": map[string]any{"arch": "amd64"}})
		if len(first) != 2 || first[ns] == nil || first["os-framework"] == nil || !reflect.DeepEqual(first, final) {
			t.Fatalf("bootstrap and full launcher must own the same two bindings for %s", tenant)
		}
	}
}
