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
	require.Nil(t, r.FrameworkValues())
	require.Nil(t, r.PlatformValues())
	entry, controller := filepath.Join(deploy, "entry-channel.yaml"), filepath.Join(deploy, "traffic-controller.yaml")
	require.NoError(t, os.WriteFile(entry, []byte("entry"), 0600))
	require.ErrorContains(t, r.BindFramework(dir), "incomplete")
	require.NoError(t, os.WriteFile(controller, []byte("rbac"), 0600))
	require.NoError(t, r.BindFramework(dir))
	require.Equal(t, map[string]any{"trafficMiddleware": true}, r.PlatformValues())
	require.Equal(t, map[string]any{"automatic": true, "listeners": true, "routes": true}, r.FrameworkValues()["trafficEntry"])
	require.Equal(t, true, r.FrameworkValues()["trafficMarketOpen"])
	require.Equal(t, map[string]any{"files": true}, r.FrameworkValues()["trafficIntegration"])
	require.Equal(t, map[string]any{"uid": "install", "desktopRead": true, "bflAppList": true}, r.FrameworkValues()["traffic"])
	require.NoError(t, os.WriteFile(entry, nil, 0600))
	require.ErrorContains(t, r.BindFramework(dir), "invalid traffic template")
	require.Nil(t, r.FrameworkValues())
	require.Nil(t, r.PlatformValues())
	require.NoError(t, os.WriteFile(entry, []byte("entry"), 0600))
	r.uid = ""
	require.ErrorContains(t, r.BindFramework(dir), "incomplete")
	require.Nil(t, r.FrameworkValues())
	require.Nil(t, r.PlatformValues())
}
