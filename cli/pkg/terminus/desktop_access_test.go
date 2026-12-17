package terminus

import (
	"os"
	"path/filepath"
	"testing"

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
		case *InstallDesktopAccess:
			require.True(t, installed)
			require.False(t, local.IgnoreError)
			grants++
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
