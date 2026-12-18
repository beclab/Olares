package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	"sigs.k8s.io/yaml"
)

func TestPackageLinkerdOwnership(t *testing.T) {
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	dist := t.TempDir()
	if err := NewManager(root, dist).Package(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dist, "wizard/config")
	mesh, err := loader.Load(filepath.Join(dir, "linkerd"))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate overlaying an installer on an older framework package.
	fw := filepath.Join(dir, "os-framework")
	stale := 0
	for _, tpl := range mesh.Templates {
		name := filepath.Base(tpl.Name)
		if strings.HasPrefix(name, "linkerd-") {
			p := filepath.Join(fw, "templates/deploy", name)
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("duplicate template %s", name)
			}
			if err := os.WriteFile(p, tpl.Data, 0644); err != nil {
				t.Fatal(err)
			}
			stale++
		}
	}
	if stale != 5 {
		t.Fatalf("expected 5 legacy templates, got %d", stale)
	}
	system, err := loader.Load(fw)
	if err != nil {
		t.Fatal(err)
	}
	for _, tpl := range system.Templates {
		if strings.HasPrefix(filepath.Base(tpl.Name), "linkerd-") {
			t.Fatalf("legacy Linkerd template loaded: %s", tpl.Name)
		}
	}
	for _, tc := range []struct {
		name, release, ns string
		upgrade, deny     bool
	}{
		{"install", "linkerd", "os-mesh", false, false},
		{"upgrade", "linkerd", "os-mesh", true, false},
		{"wrong namespace", "linkerd", "default", false, true},
		{"wrong owner", "os-framework", "os-mesh", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := chartutil.ReleaseOptions{Name: tc.release, Namespace: tc.ns, IsInstall: !tc.upgrade, IsUpgrade: tc.upgrade, Revision: 1}
			v, err := chartutil.ToRenderValues(mesh, nil, opts, chartutil.DefaultCapabilities)
			if err != nil {
				t.Fatal(err)
			}
			files, err := engine.Render(mesh, v)
			if tc.deny {
				if err == nil || !strings.Contains(err.Error(), "Linkerd requires release") {
					t.Fatalf("unexpected owner validation: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			hooks, objects, err := releaseutil.SortManifests(files, chartutil.DefaultVersionSet, releaseutil.InstallOrder)
			if err != nil {
				t.Fatal(err)
			}
			if len(objects) != 33 || len(hooks) != 10 {
				t.Fatalf("objects=%d hooks=%d", len(objects), len(hooks))
			}
			checked := 0
			for _, obj := range objects {
				if obj.Head.Kind == "Secret" || strings.Contains(obj.Content, "PRIVATE KEY") {
					t.Fatalf("chart owns PKI in %s", obj.Name)
				}
				if !strings.HasSuffix(obj.Head.Kind, "WebhookConfiguration") {
					continue
				}
				var config struct {
					Webhooks []struct{ ClientConfig map[string]any }
				}
				if err := yaml.Unmarshal([]byte(obj.Content), &config); err != nil {
					t.Fatal(err)
				}
				if len(config.Webhooks) != 1 || config.Webhooks[0].ClientConfig["service"] == nil {
					t.Fatalf("missing service in %s", obj.Name)
				}
				if _, ok := config.Webhooks[0].ClientConfig["caBundle"]; ok {
					t.Fatalf("chart owns caBundle in %s", obj.Name)
				}
				checked++
			}
			if checked != 3 {
				t.Fatalf("expected three webhooks, got %d", checked)
			}
		})
	}
}
