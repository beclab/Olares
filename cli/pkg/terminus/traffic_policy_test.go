package terminus

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/trafficpolicy"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
)

func TestSystemChartsAndInitialAccessBarrier(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "wizard", "config")
	write := func(name string) {
		file := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0700))
		require.NoError(t, os.WriteFile(file, []byte("test"), 0600))
	}
	_, err := HasTrafficRelease(dir)
	require.Error(t, err)
	write("settings/Chart.yaml")
	for _, name := range []string{"systemserver", "system-apps", "wizard"} {
		write("apps/" + name + "/Chart.yaml")
	}
	enabled, err := HasTrafficRelease(dir)
	require.NoError(t, err)
	require.False(t, enabled)
	apps, err := UserCharts(filepath.Join(root, "apps"), enabled)
	require.NoError(t, err)
	require.Contains(t, apps, "systemserver")
	write("os-framework/templates/deploy/traffic-controller.yaml")
	_, err = HasTrafficRelease(dir)
	require.ErrorContains(t, err, "incomplete")
	for _, crd := range []string{"appcapabilitysets", "appaccesspolicies", "appaccessrequests"} {
		write("settings/templates/crds/" + crd + ".access.olares.io.yaml")
	}
	enabled, err = HasTrafficRelease(dir)
	require.NoError(t, err)
	require.True(t, enabled)
	apps, err = UserCharts(filepath.Join(root, "apps"), enabled)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"system-apps", "wizard"}, apps)

	m := new(InstallAppsModule)
	m.Init()
	installed, barriers := false, 0
	for idx, step := range m.Tasks {
		switch step.(*task.LocalTask).Action.(type) {
		case *InstallApps:
			installed = true
		case *WaitForDesktopAccess:
			require.True(t, installed)
			require.Equal(t, len(m.Tasks)-1, idx)
			barriers++
		}
	}
	require.Equal(t, 1, barriers)
}

func TestFinishSystemChartsOwnsDeadline(t *testing.T) {
	// Callers cannot pass the expired Framework Helm context to this phase.
	pipeline := cache.NewCache()
	require.ErrorContains(t, FinishSystemCharts(nil, pipeline, ""), "missing traffic policy rollout")
	pipeline.Set(trafficpolicy.Name, (*trafficpolicy.Rollout)(nil))
	require.ErrorContains(t, FinishSystemCharts(nil, pipeline, ""), "missing traffic policy rollout")
	pipeline.Set(trafficpolicy.Name, new(trafficpolicy.Rollout))
	require.ErrorContains(t, FinishSystemCharts(&rest.Config{Host: "https://localhost"}, pipeline, ""), "missing traffic rollout receipt")
}

func TestRequireTrafficRollout(t *testing.T) {
	pipeline := cache.NewCache()
	require.ErrorContains(t, RequireTrafficRollout(pipeline), "missing traffic policy rollout")
	pipeline.Set(trafficpolicy.Name, (*trafficpolicy.Rollout)(nil))
	require.Error(t, RequireTrafficRollout(pipeline))
	pipeline.Set(trafficpolicy.Name, new(trafficpolicy.Rollout))
	require.NoError(t, RequireTrafficRollout(pipeline))
}
