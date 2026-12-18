package terminus

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/stretchr/testify/require"
)

type desktopRuntime struct {
	connector.Runtime
	dir string
}

func (r desktopRuntime) GetInstallerDir() string { return r.dir }

func TestDesktopAccessFollowsBuiltInApps(t *testing.T) {
	m := &InstallAppsModule{}
	m.Init()
	installed, grants := false, 0
	for _, step := range m.Tasks {
		local, ok := step.(*task.LocalTask)
		require.True(t, ok)
		switch action := local.Action.(type) {
		case *InstallApps:
			installed = true
		case *WaitForDesktopAccess:
			require.True(t, installed)
			require.False(t, local.IgnoreError)
			grants++
			action.PipelineCache = cache.NewCache()
			// A previous release has neither the access CRDs nor the controller.
			run := desktopRuntime{dir: t.TempDir()}
			chart := filepath.Join(run.dir, "wizard/config/settings/Chart.yaml")
			require.NoError(t, os.MkdirAll(filepath.Dir(chart), 0700))
			require.NoError(t, os.WriteFile(chart, []byte("name: settings"), 0600))
			require.NoError(t, action.Execute(run))
			marker := filepath.Join(run.dir, "wizard/config/os-framework/templates/deploy/traffic-controller.yaml")
			require.NoError(t, os.MkdirAll(filepath.Dir(marker), 0700))
			require.NoError(t, os.WriteFile(marker, []byte("controller"), 0600))
			require.ErrorContains(t, action.Execute(run), "incomplete access release")
		}
	}
	require.Equal(t, 1, grants)
}

func TestWizardCompatibility(t *testing.T) {
	dir := t.TempDir()
	check := func(want bool, bad bool) {
		t.Helper()
		ok, err := HasTrafficRelease(dir)
		require.Equal(t, want, ok)
		if bad {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
	}
	write := func(name, content string) {
		f := filepath.Join(dir, "wizard/config", name)
		require.NoError(t, os.MkdirAll(filepath.Dir(f), 0700))
		require.NoError(t, os.WriteFile(f, []byte(content), 0600))
	}
	check(false, true)
	write("settings/Chart.yaml", "")
	check(false, true)
	write("settings/Chart.yaml", "name: settings")
	check(false, false)
	marker := "os-framework/templates/deploy/traffic-controller.yaml"
	write(marker, "")
	check(false, true)
	write(marker, "controller")
	check(false, true)
	for _, name := range []string{"appcapabilitysets", "appaccesspolicies", "appaccessrequests"} {
		write("settings/templates/crds/"+name+".access.olares.io.yaml", name)
	}
	check(true, false)
}

func TestCurrentWizardDoesNotInstallStaleTenantProxy(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"systemserver", "system-apps", ".backup", "wizard"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, n), 0700))
	}
	names, err := UserCharts(dir, true)
	require.NoError(t, err)
	require.Equal(t, []string{"system-apps", "wizard"}, names)
	old, err := UserCharts(dir, false)
	require.NoError(t, err)
	require.Contains(t, old, "systemserver")
}
