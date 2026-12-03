package terminus

import (
	"os"
	"path/filepath"
	"testing"
)

func TestColdInstallSelectsControllerAndLegacyTAPRCharts(t *testing.T) {
	dir := t.TempDir()
	deploy := filepath.Join(dir, "templates", "deploy")
	if err := os.MkdirAll(deploy, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := stagedPlatformChart(dir); err == nil {
		t.Fatal("cold start accepted an incomplete wizard")
	}
	template, err := os.ReadFile("../../../platform/tapr/.olares/config/cluster/deploy/middleware_deploy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(deploy, "middleware_deploy.yaml")
	if err := os.WriteFile(path, template, 0600); err != nil {
		t.Fatal(err)
	}
	if controller, err := stagedPlatformChart(dir); err != nil || !controller {
		t.Fatal("current wizard required a retired Helm policy", controller, err)
	}
	if err := os.WriteFile(path, []byte("kind: Deployment"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deploy, "middleware_http_mesh.yaml"), []byte("kind: Server"), 0600); err != nil {
		t.Fatal(err)
	}
	if controller, err := stagedPlatformChart(dir); err != nil || controller {
		t.Fatal("stored legacy chart lost its rollout path", controller, err)
	}
}
