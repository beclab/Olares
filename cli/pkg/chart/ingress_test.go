package chart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/api/manifest"
	oac "github.com/beclab/oac"
	"sigs.k8s.io/yaml"
)

func assertNoIngressTemplates(t *testing.T, chartDir string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(chartDir, "templates"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "ingress-") {
			t.Fatalf("Olares entrance must replace generated Ingress: %s", entry.Name())
		}
	}
}

func TestFromComposeReplacesIngressWithManifestEntrance(t *testing.T) {
	root := t.TempDir()
	composePath := filepath.Join(root, "compose.yaml")
	body := `services:
  web:
    image: nginxinc/nginx-unprivileged:1.27
    user: "101:101"
    ports:
      - "8080:8080"
    labels:
      kompose.service.expose: "web.example.com"
`
	if err := os.WriteFile(composePath, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	chartDir := filepath.Join(root, "ingressapp")
	result, err := FromCompose(Options{ComposeFiles: []string{composePath}, OutputDir: chartDir, Name: "ingressapp"})
	if err != nil {
		t.Fatal(err)
	}
	assertNoIngressTemplates(t, chartDir)
	if _, err := os.Stat(filepath.Join(chartDir, "templates", "service-web.yaml")); err != nil {
		t.Fatal("entrance Service must be retained:", err)
	}
	raw, err := os.ReadFile(filepath.Join(chartDir, appCfgFileName))
	if err != nil {
		t.Fatal(err)
	}
	var cfg manifest.AppConfiguration
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Entrances) != 1 || cfg.Entrances[0].Host != "web" || cfg.Entrances[0].Port != 8080 {
		t.Fatalf("unexpected manifest entrances: %#v", cfg.Entrances)
	}
	notice := strings.Join(result.Notices, "\n")
	for _, want := range []string{`Ingress "web"`, "was dropped", "OlaresManifest.yaml entrances", "custom host/path routing manually"} {
		if !strings.Contains(notice, want) {
			t.Fatalf("missing notice %q in %s", want, notice)
		}
	}
	assertChartInvariants(t, chartDir)
	for _, stage := range []oac.Stage{oac.StageListing, oac.StageInstallation} {
		t.Run(string(stage), func(t *testing.T) {
			if err := oac.Lint(chartDir, oac.WithAutoOwnerScenarios(), oac.WithStage(stage)); err != nil {
				t.Fatalf("converted chart must pass %s policy: %v", stage, err)
			}
		})
	}
}
