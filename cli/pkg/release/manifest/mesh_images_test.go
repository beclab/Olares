package manifest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/internal/meshtest"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"sigs.k8s.io/kustomize/kyaml/yaml"
)

func TestTrafficImagesAreDiscoveredFromComponentManifests(t *testing.T) {
	root := "../../../.."
	fixture := t.TempDir()
	for _, name := range []string{
		"framework/app-service/.olares/config/cluster/deploy/appservice_deploy.yaml",
		"framework/l4-bfl-proxy/.olares/Olares.yaml",
	} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(fixture, name)
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, raw, 0644); err != nil {
			t.Fatal(err)
		}
	}

	manager := NewManager(fixture, fixture, "", false)
	if err := manager.scan(); err != nil {
		t.Fatal(err)
	}

	controller, err := loader.Load(filepath.Join(root, "build/base-package/wizard/config/traffic-policy-controller"))
	if err != nil {
		t.Fatal(err)
	}
	rendered := renderTestChart(t, controller, "os-app-access", map[string]any{
		"helmInstaller": "system:admin|",
		"image":         "image-override-must-be-ignored",
	})
	image := renderedImage(t, rendered, "image:")
	if !strings.HasPrefix(image, "beclab/app-service@sha256:") || !slices.Contains(manager.extractedImages, image) {
		t.Fatalf("controller image %q is missing from the app-service archive inputs: %v", image, manager.extractedImages)
	}

	entry := &chart.Chart{Metadata: &chart.Metadata{Name: "entry"}}
	for filename, component := range map[string]string{"entry-channel.yaml": "app-gateway", "activation-guard.yaml": "bfl"} {
		raw, err := os.ReadFile(filepath.Join(root, "framework", component, ".olares/config/cluster/deploy", filename))
		if err != nil {
			t.Fatal(err)
		}
		entry.Templates = append(entry.Templates, &chart.File{Name: "templates/" + filename, Data: raw})
	}
	rendered = renderTestChart(t, entry, "os-framework", map[string]any{
		"trafficEntry":       map[string]any{"automatic": true, "listeners": true, "routes": true, "proxyImage": "override"},
		"traffic":            map[string]any{"uid": "release-uid", "bflAppList": true},
		"trafficDesktop":     map[string]any{"marketOpen": true},
		"trafficIntegration": map[string]any{"files": true},
		"trafficAdmission":   true,
		"trafficAuth":        true,
		"trafficMarketOpen":  true,
	})
	image = renderedImage(t, rendered, "proxyImage:")
	if !strings.HasPrefix(image, "beclab/l4-bfl-proxy@sha256:") || !slices.Contains(manager.extractedImages, image) {
		t.Fatalf("L4 image %q is missing from the offline archive inputs: %v", image, manager.extractedImages)
	}
	if !strings.Contains(rendered, "variables.container.image == \""+image+"\"") {
		t.Fatalf("activation guard does not pin the L4 release image %q", image)
	}
}

func TestLauncherPrebuiltImageMatchesDeployment(t *testing.T) {
	const source = "../../../../framework/bfl/.olares"
	raw, err := os.ReadFile(filepath.Join(source, "Olares.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest OlaresManifest
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	template, err := os.ReadFile(filepath.Join(source, "config/launcher/templates/bfl_deploy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, image := range manifest.Output.Containers {
		if strings.HasPrefix(image.Name, "beclab/bfl@sha256:") && strings.Contains(string(template), "image: "+image.Name+"\n") {
			return
		}
	}
	t.Fatal("launcher deployment must use the BFL image declared for offline publishing")
}

func renderedImage(t *testing.T, manifest, field string) string {
	t.Helper()
	for _, line := range strings.Split(manifest, "\n") {
		if image, ok := strings.CutPrefix(strings.TrimSpace(line), field); ok {
			return strings.Trim(strings.TrimSpace(image), "\"")
		}
	}
	t.Fatalf("missing %s in Helm output", field)
	return ""
}

func renderTestChart(t *testing.T, c *chart.Chart, namespace string, values map[string]any) string {
	t.Helper()
	vals, err := chartutil.ToRenderValues(c, values, chartutil.ReleaseOptions{Name: c.Name(), Namespace: namespace, Revision: 1, IsInstall: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lookup := meshtest.NewLookup(meshtest.Namespace("release-uid"), meshtest.Status("release-uid"))
	if namespace == "os-app-access" {
		lookup = meshtest.NewLookup(meshtest.ControllerNamespace("release-uid", "executor-uid"), meshtest.Account("release-uid", "executor-uid"))
	}
	files, err := engine.RenderWithClientProvider(c, vals, lookup)
	if err != nil {
		t.Fatal(err)
	}
	var rendered strings.Builder
	for _, manifest := range files {
		rendered.WriteString(manifest)
		rendered.WriteByte('\n')
	}
	return rendered.String()
}
