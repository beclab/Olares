package terminus

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"helm.sh/helm/v3/pkg/chartutil"
)

func validateUserChartSources(configDir string) error {
	checkChart := func(dir string) error {
		info, err := os.Stat(filepath.Join(dir, "Chart.yaml"))
		if err != nil {
			return fmt.Errorf("validate user chart %s: %w", dir, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("invalid Chart.yaml in %s", dir)
		}
		return nil
	}
	if err := checkChart(filepath.Join(configDir, "launcher")); err != nil {
		return err
	}
	appsDir := filepath.Join(configDir, "apps")
	entries, err := os.ReadDir(appsDir)
	if err != nil {
		return fmt.Errorf("read user chart bundle: %w", err)
	}
	chartCount := 0
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if err := checkChart(filepath.Join(appsDir, entry.Name())); err != nil {
			return err
		}
		chartCount++
	}
	if chartCount == 0 {
		return fmt.Errorf("no user application charts in %s", appsDir)
	}
	for _, name := range []string{"auth", "systemserver", "wizard"} {
		if err := checkChart(filepath.Join(appsDir, name)); err != nil {
			return err
		}
	}
	// The controller bundle must carry the enrollment inputs for both the
	// first activation and future tenants copied onto the app-service PVC.
	launcherTemplates := filepath.Join(configDir, "launcher", "templates")
	launcher, enrollmentErr := os.ReadFile(filepath.Join(launcherTemplates, "bfl-api-mtls.yaml"))
	if enrollmentErr != nil && !os.IsNotExist(enrollmentErr) {
		return enrollmentErr
	}
	if strings.Contains(string(launcher), "olares-traffic-policy-controller") {
		launcherChart, err := chartutil.LoadChartfile(filepath.Join(configDir, "launcher", "Chart.yaml"))
		if err != nil {
			return err
		}
		for _, dep := range launcherChart.Dependencies {
			if dep.Name != fm.LauncherEnrollmentChart {
				continue
			}
			child := filepath.Join(configDir, "launcher", "charts", dep.Name)
			if err := checkChart(child); err != nil {
				return err
			}
			if _, err := os.Stat(filepath.Join(child, "templates", "traffic-policy-enrollment.yaml")); err != nil {
				return err
			}
		}
		for _, templates := range []string{launcherTemplates, filepath.Join(appsDir, "systemserver", "templates"), filepath.Join(appsDir, "infisical", "templates"), filepath.Join(appsDir, "system-apps", "templates")} {
			if _, err := os.Stat(filepath.Join(templates, "traffic-policy-enrollment.yaml")); err != nil {
				return fmt.Errorf("incomplete controller mesh bundle: %w", err)
			}
		}
	}
	// Bundles that contain the nonce policy must also include its compatible
	// receiver and the dedicated frontend identity used during activation.
	nonce := filepath.Join(appsDir, "systemserver", "templates", "nonce-mesh.yaml")
	if _, err := os.Stat(nonce); os.IsNotExist(err) {
		if strings.Contains(string(launcher), `"frontend-modules"`) || strings.Contains(string(launcher), "olares-traffic-policy-controller") {
			return fmt.Errorf("full HTTP mesh bundle is missing %s", nonce)
		}
		return nil
	} else if err != nil {
		return fmt.Errorf("inspect activation nonce policy: %w", err)
	}
	for _, contract := range []struct{ chart, file, marker string }{
		{"auth", "auth_deploy.yaml", "serviceAccountName: bfl-login"},
		{"systemserver", "systemserver_deploy.yaml", "name: NONCE_AUTHORIZATION_MODE"},
	} {
		source, err := os.ReadFile(filepath.Join(appsDir, contract.chart, "templates", contract.file))
		if err != nil {
			return fmt.Errorf("read activation template %s: %w", contract.file, err)
		}
		if !strings.Contains(string(source), contract.marker) {
			return fmt.Errorf("activation template %s is incompatible with the nonce policy", contract.file)
		}
	}
	return nil
}

// Stage both trees on the PVC and publish a single relative symlink by rename.
// Keep previous generations so an in-flight user creation can finish with
// the chart paths it resolved before the publication.
func publishUserChartBundle(configDir, pod string, run func(...string) (string, error)) error {
	exec := func(args ...string) (string, error) {
		return run(append([]string{"exec", pod, "-c", "app-service", "--"}, args...)...)
	}
	stage, err := exec("mktemp", "-d", "/userapps/.bundle.XXXXXXXX")
	if err != nil {
		return fmt.Errorf("stage user chart bundle: %w", err)
	}
	stage = strings.TrimSpace(stage)
	name := filepath.Base(stage)
	if stage != "/userapps/"+name || !strings.HasPrefix(name, ".bundle.") ||
		len(name) != len(".bundle.XXXXXXXX") || strings.ContainsAny(strings.TrimPrefix(name, ".bundle."), "/. \t\n") {
		return fmt.Errorf("invalid user chart staging path")
	}
	for _, tree := range []string{"launcher", "apps"} {
		// Copy into the staging parent: kubectl cp may append the basename
		// when the destination already exists.
		if _, err := run("cp", filepath.Join(configDir, tree), pod+":"+stage, "-c", "app-service"); err != nil {
			_, _ = exec("rm", "-rf", stage)
			return fmt.Errorf("copy user chart tree %s: %w", tree, err)
		}
	}
	const publish = `set -eu
test -s "$1/launcher/Chart.yaml"
test -s "$1/apps/systemserver/Chart.yaml"
test -s "$1/apps/wizard/Chart.yaml"
test -s "$1/apps/auth/Chart.yaml"
ln -s "$2" "$1/current"
mv -Tf "$1/current" /userapps/current`
	if _, err := exec("/busybox/sh", "-c", publish, "publish-user-charts", stage, name); err != nil {
		return fmt.Errorf("publish user chart bundle: %w", err)
	}
	return nil
}
