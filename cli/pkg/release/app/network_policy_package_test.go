package app

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/bootstrap/trafficpolicy/releasefiles"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/stretchr/testify/require"
)

func TestReleasePackagesDirectAuthCharts(t *testing.T) {
	root, err := filepath.Abs("../../../..")
	require.NoError(t, err)
	t.Chdir(root)
	dist := filepath.Join(t.TempDir(), "dist")
	cmd := exec.Command("bash", "build/package.sh")
	cmd.Env = append(os.Environ(), "DIST_PATH="+dist)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	native := t.TempDir()
	require.NoError(t, NewManager(root, native).Package())

	source, err := os.ReadFile("cli/pkg/bootstrap/trafficpolicy/olares-traffic-policy-controller.yaml")
	require.NoError(t, err)
	pin := regexp.MustCompile(`beclab/app-service@sha256:[0-9a-f]{64}`).Find(source)
	require.NotEmpty(t, pin)
	for _, dir := range []string{dist, native} {
		config := filepath.Join(dir, "wizard", "config")
		assertNoPackagedMeshTemplates(t, config)
		wantTraffic, err := releasefiles.Read("build/base-package")
		require.NoError(t, err)
		gotTraffic, err := releasefiles.Read(dir)
		require.NoError(t, err)
		require.Equal(t, wantTraffic, gotTraffic)
		// A repeated build must drop obsolete documents and refresh RBAC.
		require.NoError(t, os.WriteFile(filepath.Join(config, "traffic-policy/services/obsolete.yaml"), []byte("{}"), 0600))
		require.NoError(t, os.WriteFile(filepath.Join(config, "settings/templates/system-serviceaccount.yaml"), []byte("stale"), 0600))
		if dir == dist {
			cmd := exec.Command("bash", "build/package.sh")
			cmd.Env = append(os.Environ(), "DIST_PATH="+dist)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
		} else {
			require.NoError(t, NewManager(root, native).Package())
		}
		gotTraffic, err = releasefiles.Read(dir)
		require.NoError(t, err)
		require.Equal(t, wantTraffic, gotTraffic)
		for path, source := range map[string]string{
			"settings/templates/system-serviceaccount.yaml":           "build/base-package/wizard/config/settings/templates/system-serviceaccount.yaml",
			"settings/templates/installer-rbac.yaml":                  "build/base-package/wizard/config/settings/templates/installer-rbac.yaml",
			"settings/templates/workload-rbac.yaml":                   "build/base-package/wizard/config/settings/templates/workload-rbac.yaml",
			"apps/systemserver/Chart.yaml":                            "framework/system-server/.olares/config/user/helm-charts/systemserver/Chart.yaml",
			"apps/system-apps/templates/bfl-myapps-compat.yaml":       "apps/.olares/config/user/helm-charts/system-apps/templates/bfl-myapps-compat.yaml",
			"apps/infisical/templates/traffic-policy-enrollment.yaml": "framework/infisical/.olares/config/user/helm-charts/infisical/templates/traffic-policy-enrollment.yaml",
			"apps/infisical/templates/infisical_deploy.yaml":          "framework/infisical/.olares/config/user/helm-charts/infisical/templates/infisical_deploy.yaml",
			"os-framework/templates/deploy/infisical_deploy.yaml":     "framework/infisical/.olares/config/cluster/deploy/infisical_deploy.yaml",
			"os-framework/templates/deploy/appservice_deploy.yaml":    "framework/app-service/.olares/config/cluster/deploy/appservice_deploy.yaml",
			"os-framework/templates/deploy/auth_backend_deploy.yaml":  "framework/authelia/.olares/config/cluster/deploy/auth_backend_deploy.yaml",
			"os-framework/templates/deploy/eg-control-plane.yaml":     "framework/app-gateway/.olares/config/cluster/deploy/eg-control-plane.yaml",
			"os-framework/values.yaml":                                "build/base-package/wizard/config/os-chart-template/values.yaml",
			"launcher/l4-proxy-release.yaml":                          "framework/l4-bfl-proxy/.olares/Olares.yaml",
			"launcher/templates/bfl_deploy.yaml":                      "framework/bfl/.olares/config/launcher/templates/bfl_deploy.yaml",
		} {
			want, err := os.ReadFile(source)
			require.NoError(t, err)
			got, err := os.ReadFile(filepath.Join(config, path))
			require.NoError(t, err)
			require.Equal(t, string(want), string(got), path)
		}
		apps := filepath.Join(config, "apps")
		selected, err := fm.FreshTenantApps(apps)
		require.NoError(t, err)
		entries, err := os.ReadDir(apps)
		require.NoError(t, err)
		var expected []string
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") && entry.Name() != "systemserver" {
				expected = append(expected, entry.Name())
			}
		}
		require.Equal(t, expected, selected)
		require.Contains(t, selected, "infisical")
		require.NoError(t, fm.CheckFreshTenantCharts(config))
		dep, err := os.ReadFile(filepath.Join(config, "os-framework/templates/deploy/appservice_deploy.yaml"))
		require.NoError(t, err)
		require.Contains(t, string(dep), string(pin))
		wizard, err := os.ReadFile(filepath.Join(apps, "wizard/templates/wizard_ingress.yaml"))
		require.NoError(t, err)
		require.NotContains(t, string(wizard), "kind:")
		for _, stale := range []string{"network-bootstrap/Chart.yaml", "settings/templates/network-bootstrap-owner.yaml", "network-policy-controller.yaml"} {
			_, err := os.Lstat(filepath.Join(config, stale))
			require.True(t, os.IsNotExist(err), stale)
		}
	}
}

// Scan the complete packaged charts, including conditionals that aren't enabled
// by the fresh-install values. Admission CEL, RBAC and CRD schemas may mention
// the group without defining a Linkerd policy instance.
func assertNoPackagedMeshTemplates(t *testing.T, root string) {
	t.Helper()
	policy := regexp.MustCompile(`(?m)^apiVersion:\s*["']?policy\.linkerd\.io/`)
	route := regexp.MustCompile(`(?m)^kind:\s*["']?HTTPRoute\b`)
	parent := regexp.MustCompile(`(?m)^\s*(-\s*)?(kind:\s*["']?Server\b|group:\s*["']?policy\.linkerd\.io\b)`)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.Contains(filepath.ToSlash(path), "/templates/") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if d.Name() == "traffic-policy-enrollment.yaml" {
			for _, option := range []string{".Values", "traffic.olares.io/mesh-options", "traffic.olares.io/receiver-pinned"} {
				if bytes.Contains(data, []byte(option)) {
					t.Errorf("packaged enrollment %s consumes an installation option %s", path, option)
				}
			}
		}
		for _, doc := range bytes.Split(data, []byte("\n---")) {
			if policy.Match(doc) || route.Match(doc) && parent.Match(doc) {
				t.Errorf("packaged Helm template defines a Linkerd resource: %s", path)
			}
		}
		return nil
	})
	require.NoError(t, err)
}
