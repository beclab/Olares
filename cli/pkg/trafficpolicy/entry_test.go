package trafficpolicy

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBindFrameworkRequiresCompleteRelease(t *testing.T) {
	dir := t.TempDir()
	deploy := filepath.Join(dir, "os-framework", "templates", "deploy")
	require.NoError(t, os.MkdirAll(deploy, 0700))
	r := Rollout{uid: "install"}
	require.NoError(t, r.BindFramework(dir))
	require.False(t, r.HasFramework())
	require.Nil(t, r.PlatformValues())
	entry, controller := filepath.Join(deploy, "entry-channel.yaml"), filepath.Join(deploy, "traffic-controller.yaml")
	require.NoError(t, os.WriteFile(entry, []byte("entry"), 0600))
	require.ErrorContains(t, r.BindFramework(dir), "incomplete")
	require.NoError(t, os.WriteFile(controller, []byte("rbac"), 0600))
	require.NoError(t, r.BindFramework(dir))
	require.Equal(t, map[string]any{"trafficMiddleware": true}, r.PlatformValues())
	require.True(t, r.HasFramework())
	require.NoError(t, os.WriteFile(entry, nil, 0600))
	require.ErrorContains(t, r.BindFramework(dir), "invalid traffic template")
	require.False(t, r.HasFramework())
	require.Nil(t, r.PlatformValues())
	require.NoError(t, os.WriteFile(entry, []byte("entry"), 0600))
	require.NoError(t, r.BindFramework(dir))
	require.True(t, r.HasFramework())
	r.uid = ""
	require.ErrorContains(t, r.BindFramework(dir), "incomplete")
	require.False(t, r.HasFramework())
	require.Nil(t, r.PlatformValues())
	r.uid = "installation-b"
	require.NoError(t, r.BindFramework(dir))
	require.True(t, r.HasFramework())
	require.Equal(t, map[string]any{"trafficMiddleware": true}, r.PlatformValues())
}
