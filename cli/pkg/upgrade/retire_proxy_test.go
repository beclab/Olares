package upgrade

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/release"
)

func TestRetireTenantProxy(t *testing.T) {
	legacy := &chart.Chart{Metadata: &chart.Metadata{Name: "systemserver", APIVersion: "v2", Version: "0.0.1"}}
	for _, n := range []string{"permission.yaml", "proxy.yaml", "systemserver_deploy.yaml"} {
		data, err := os.ReadFile("testdata/systemserver/" + n)
		require.NoError(t, err)
		legacy.Templates = append(legacy.Templates, &chart.File{Name: "templates/" + n, Data: data})
	}
	for _, name := range []string{"systemserver", "systemserver-alice"} {
		values, err := chartutil.ToRenderValues(legacy, map[string]interface{}{"bfl": map[string]interface{}{"username": "alice"}}, chartutil.ReleaseOptions{Name: name, Namespace: "user-space-alice"}, nil)
		require.NoError(t, err)
		docs, err := engine.Render(legacy, values)
		require.NoError(t, err)
		r := release.Release{Name: name, Namespace: "user-space-alice", Chart: legacy, Info: &release.Info{Status: release.StatusDeployed}}
		for _, doc := range docs {
			r.Manifest += doc + "\n"
		}
		require.NoError(t, checkTenantProxy(&r, name, "alice"))
		require.Error(t, checkTenantProxy(&r, name, "bob"))
		require.Error(t, checkTenantProxy(&r, "other", "alice"))
		for from, to := range map[string]string{
			"namespace: user-system-alice":          "namespace: user-system-bob",
			"name: secret":                          "name: unrelated",
			"name: sys-editor-role":                 "name: cluster-admin",
			"name: user-backend":                    "name: privileged",
			"serviceAccountName: bytetrade-sys-ops": "serviceAccountName: default",
			"kind: Deployment":                      "kind: DaemonSet",
			"kind: ClusterRoleBinding":              "kind: RoleBinding",
		} {
			bad := r
			bad.Manifest = strings.ReplaceAll(r.Manifest, from, to)
			require.NotEqual(t, r.Manifest, bad.Manifest)
			require.Error(t, checkTenantProxy(&bad, name, "alice"), from)
		}
		r.Hooks = []*release.Hook{{Name: "unexpected"}}
		require.Error(t, checkTenantProxy(&r, name, "alice"))
	}
}
