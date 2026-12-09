package utils

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
)

type helmWaitRecorder struct {
	fake.PrintingKubeClient
	timeout time.Duration
}

func (r *helmWaitRecorder) Wait(_ kube.ResourceList, timeout time.Duration) error {
	r.timeout = timeout
	return nil
}

func TestHelmUpgradeWaitHasFullRolloutTimeout(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Chart.yaml"), []byte("apiVersion: v2\nname: launcher\nversion: 1.0.0\n"), 0600))
	client := &helmWaitRecorder{PrintingKubeClient: fake.PrintingKubeClient{Out: io.Discard}}
	cfg := &action.Configuration{
		Capabilities: chartutil.DefaultCapabilities,
		Releases:     storage.Init(driver.NewMemory()),
		KubeClient:   client,
		Log:          t.Logf,
	}
	initial := &release.Release{
		Name: "launcher", Namespace: "test", Version: 1,
		Info:  &release.Info{Status: release.StatusDeployed},
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: "launcher", Version: "1.0.0"}},
	}
	require.NoError(t, cfg.Releases.Create(initial))
	require.NoError(t, upgradeCharts(t.Context(), cfg, cli.New(), "launcher", dir, "", "test", nil, true, true))
	if client.timeout != 5*time.Minute {
		t.Fatalf("Helm waited with timeout %v, want 5 minutes", client.timeout)
	}
}
