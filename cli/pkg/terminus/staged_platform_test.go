package terminus

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestColdInstallSelectsControllerAndLegacyTAPRCharts(t *testing.T) {
	dir := t.TempDir()
	deploy := filepath.Join(dir, "templates", "deploy")
	require.NoError(t, os.MkdirAll(deploy, 0700))
	if _, err := stagedPlatformChart(dir); err == nil {
		t.Fatal("cold start accepted an incomplete wizard")
	}
	template, err := os.ReadFile("../../../platform/tapr/.olares/config/cluster/deploy/middleware_deploy.yaml")
	require.NoError(t, err)
	path := filepath.Join(deploy, "middleware_deploy.yaml")
	require.NoError(t, os.WriteFile(path, template, 0600))
	if controller, err := stagedPlatformChart(dir); err != nil || !controller {
		t.Fatal("current wizard required a retired Helm policy", controller, err)
	}
	require.NoError(t, os.WriteFile(path, []byte("kind: Deployment"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(deploy, "middleware_http_mesh.yaml"), []byte("kind: Server"), 0600))
	if controller, err := stagedPlatformChart(dir); err != nil || controller {
		t.Fatal("stored legacy chart lost its rollout path", controller, err)
	}
}
