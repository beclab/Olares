package helm

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
)

const pendingTestRelease = "demo"

func newPendingTestConfig() *action.Configuration {
	return &action.Configuration{
		Releases:     storage.Init(driver.NewMemory()),
		KubeClient:   &kubefake.PrintingKubeClient{Out: io.Discard},
		Capabilities: chartutil.DefaultCapabilities,
		Log:          func(string, ...interface{}) {},
	}
}

func pendingTestChart() *chart.Chart {
	return &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: pendingTestRelease, Version: "0.1.0"},
		Templates: []*chart.File{{
			Name: "templates/cm.yaml",
			Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: demo\n"),
		}},
	}
}

func storeRevision(t *testing.T, cfg *action.Configuration, version int, status release.Status) {
	t.Helper()
	rel := &release.Release{
		Name:      pendingTestRelease,
		Namespace: "demo-ns",
		Chart:     pendingTestChart(),
		Config:    map[string]interface{}{},
		Info:      &release.Info{Status: status},
		Version:   version,
	}
	if err := cfg.Releases.Create(rel); err != nil {
		t.Fatalf("create v%d: %v", version, err)
	}
}

func revisionStatus(t *testing.T, cfg *action.Configuration, version int) release.Status {
	t.Helper()
	rel, err := cfg.Releases.Get(pendingTestRelease, version)
	if err != nil {
		t.Fatalf("get v%d: %v", version, err)
	}
	return rel.Info.Status
}

func TestReclaimPendingReleaseMarksPendingUpgradeFailed(t *testing.T) {
	cfg := newPendingTestConfig()
	storeRevision(t, cfg, 1, release.StatusDeployed)
	storeRevision(t, cfg, 2, release.StatusPendingUpgrade)

	if err := reclaimPendingRelease(cfg, pendingTestRelease); err != nil {
		t.Fatalf("reclaimPendingRelease: %v", err)
	}
	if got := revisionStatus(t, cfg, 2); got != release.StatusFailed {
		t.Fatalf("v2 status = %s, want failed", got)
	}
	if got := revisionStatus(t, cfg, 1); got != release.StatusDeployed {
		t.Fatalf("v1 status = %s, want deployed", got)
	}
}

func TestReclaimPendingReleaseLeavesOtherPendingStatesAlone(t *testing.T) {
	for _, status := range []release.Status{
		release.StatusPendingInstall,
		release.StatusPendingRollback,
	} {
		t.Run(status.String(), func(t *testing.T) {
			cfg := newPendingTestConfig()
			storeRevision(t, cfg, 1, release.StatusDeployed)
			storeRevision(t, cfg, 2, status)

			if err := reclaimPendingRelease(cfg, pendingTestRelease); err != nil {
				t.Fatalf("reclaimPendingRelease: %v", err)
			}
			if got := revisionStatus(t, cfg, 2); got != status {
				t.Fatalf("v2 status = %s, want %s", got, status)
			}
		})
	}
}

func TestReclaimPendingReleaseLeavesSettledReleaseAlone(t *testing.T) {
	cfg := newPendingTestConfig()
	storeRevision(t, cfg, 1, release.StatusDeployed)

	if err := reclaimPendingRelease(cfg, pendingTestRelease); err != nil {
		t.Fatalf("reclaimPendingRelease: %v", err)
	}
	if got := revisionStatus(t, cfg, 1); got != release.StatusDeployed {
		t.Fatalf("v1 status = %s, want deployed", got)
	}
}

func TestReclaimPendingReleaseIgnoresMissingRelease(t *testing.T) {
	if err := reclaimPendingRelease(newPendingTestConfig(), pendingTestRelease); err != nil {
		t.Fatalf("reclaimPendingRelease on missing release: %v", err)
	}
}

func TestUpgradeReleaseChartsRecoversStalePendingUpgrade(t *testing.T) {
	cfg := newPendingTestConfig()
	storeRevision(t, cfg, 1, release.StatusDeployed)
	storeRevision(t, cfg, 2, release.StatusPendingUpgrade)

	err := UpgradeReleaseCharts(context.Background(), cfg, pendingTestRelease, "demo-ns", pendingTestChart(), nil)
	if err != nil {
		t.Fatalf("UpgradeReleaseCharts: %v", err)
	}
	if got := revisionStatus(t, cfg, 2); got != release.StatusFailed {
		t.Fatalf("v2 status = %s, want failed", got)
	}
	if got := revisionStatus(t, cfg, 3); got != release.StatusDeployed {
		t.Fatalf("v3 status = %s, want deployed", got)
	}
}

func TestUpgradeChartsRecoversStalePendingUpgrade(t *testing.T) {
	cfg := newPendingTestConfig()
	storeRevision(t, cfg, 1, release.StatusDeployed)
	storeRevision(t, cfg, 2, release.StatusPendingUpgrade)

	chartDir := filepath.Join(t.TempDir(), pendingTestRelease)
	if err := chartutil.SaveDir(pendingTestChart(), filepath.Dir(chartDir)); err != nil {
		t.Fatalf("save chart: %v", err)
	}
	if _, err := os.Stat(filepath.Join(chartDir, "Chart.yaml")); err != nil {
		t.Fatalf("chart not saved: %v", err)
	}

	err := UpgradeCharts(context.Background(), cfg, cli.New(), pendingTestRelease, chartDir, "", "demo-ns", nil, ReuseValues)
	if err != nil {
		t.Fatalf("UpgradeCharts: %v", err)
	}
	if got := revisionStatus(t, cfg, 2); got != release.StatusFailed {
		t.Fatalf("v2 status = %s, want failed", got)
	}
	if got := revisionStatus(t, cfg, 3); got != release.StatusDeployed {
		t.Fatalf("v3 status = %s, want deployed", got)
	}
}
