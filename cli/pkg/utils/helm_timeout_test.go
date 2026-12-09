package utils

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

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
	if err := os.WriteFile(filepath.Join(dir, "Chart.yaml"), []byte("apiVersion: v2\nname: launcher\nversion: 1.0.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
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
	if err := cfg.Releases.Create(initial); err != nil {
		t.Fatal(err)
	}
	if err := upgradeCharts(t.Context(), cfg, cli.New(), "launcher", dir, "", "test", nil, true, true); err != nil {
		t.Fatal(err)
	}
	if client.timeout != 5*time.Minute {
		t.Fatalf("Helm waited with timeout %v, want 5 minutes", client.timeout)
	}
}
