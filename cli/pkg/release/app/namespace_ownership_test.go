package app

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestFreshInstallMeshNamespacesBelongToSettings(t *testing.T) {
	root := "../../../.."
	dist := t.TempDir()
	manager := NewManager(root, dist)
	if err := manager.packageModule("framework"); err != nil {
		t.Fatal(err)
	}

	settingsPath := filepath.Join(root, "build/base-package/wizard/config/settings/templates/system_namespace.yaml")
	settings, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	settingsChart := &chart.Chart{
		Metadata:  &chart.Metadata{Name: "settings", Version: "0.1.0"},
		Templates: []*chart.File{{Name: "templates/system_namespace.yaml", Data: settings}},
	}
	values, err := chartutil.ToRenderValues(settingsChart, map[string]any{"user": map[string]any{"name": "owner"}},
		chartutil.ReleaseOptions{Name: "settings", Namespace: "default", IsInstall: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(settingsChart, values)
	if err != nil {
		t.Fatal(err)
	}

	owners := make(map[string]string)
	settingsLabels := make(map[string]string)
	addNamespaces := func(chartName, manifest string) {
		t.Helper()
		decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
		for {
			var obj unstructured.Unstructured
			err := decoder.Decode(&obj)
			if err == io.EOF {
				return
			}
			if err != nil {
				t.Fatalf("decode %s: %v", chartName, err)
			}
			if obj.GetKind() != "Namespace" {
				continue
			}
			name := obj.GetName()
			if owner, exists := owners[name]; exists {
				t.Fatalf("namespace %s is declared by both %s and %s", name, owner, chartName)
			}
			owners[name] = chartName
			if chartName == "settings" {
				settingsLabels[name] = obj.GetLabels()["traffic.olares.io/group"]
			}
		}
	}
	addNamespaces("settings", rendered["settings/templates/system_namespace.yaml"])

	frameworkDir := filepath.Join(dist, "wizard/config/os-framework/templates/deploy")
	files, err := filepath.Glob(filepath.Join(frameworkDir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no os-framework deploy templates were packaged")
	}
	for _, file := range files {
		manifest, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		// Other deployment templates can require unrelated installation values.
		for _, document := range bytes.Split(manifest, []byte("\n---")) {
			if bytes.Contains(document, []byte("\nkind: Namespace\n")) {
				addNamespaces("os-framework", string(document))
			}
		}
	}
	for name, group := range map[string]string{"os-network": "l4", "os-gateway": "gateway", "os-mesh": "mesh"} {
		if owners[name] != "settings" || settingsLabels[name] != group {
			t.Errorf("namespace %s must be declared by settings with traffic group %q", name, group)
		}
	}
}
