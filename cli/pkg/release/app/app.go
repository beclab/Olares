package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/util"
)

type Manager struct {
	olaresRepoRoot string
	distPath       string
}

func NewManager(olaresRepoRoot, distPath string) *Manager {
	return &Manager{
		olaresRepoRoot: olaresRepoRoot,
		distPath:       distPath,
	}
}

func (m *Manager) Package() error {
	modules := []string{"apps", "framework", "daemon", "infrastructure", "platform", "vendor"}
	buildTemplate := "build/base-package"

	// Rebuild the generated grant directories from this release only.
	const chart = "wizard/config/traffic-policy-controller"
	if src, err := os.Stat(filepath.Join(buildTemplate, chart)); err != nil {
		return err
	} else if dst, err := os.Stat(filepath.Join(m.distPath, chart)); err == nil && os.SameFile(src, dst) {
		return fmt.Errorf("package output cannot replace the traffic chart source")
	}
	for _, dir := range []string{"components", "builtin"} {
		if err := util.RemoveDir(filepath.Join(m.distPath, chart, dir)); err != nil {
			return err
		}
	}

	// Copy template files
	if err := util.CopyDirectory(buildTemplate, m.distPath); err != nil {
		return err
	}

	osChartTemplatePath := "wizard/config/os-chart-template"
	for _, osm := range []string{"os-platform", "os-framework"} {
		if err := util.CopyDirectory(filepath.Join(buildTemplate, osChartTemplatePath), filepath.Join(m.distPath, fmt.Sprintf("/wizard/config/%s", osm))); err != nil {
			return err
		}
	}

	if err := util.RemoveDir(filepath.Join(m.distPath, osChartTemplatePath)); err != nil {
		return err
	}

	// Package modules
	for _, mod := range modules {
		if err := m.packageModule(mod); err != nil {
			return err
		}
	}

	if err := m.packageLinkerd(); err != nil {
		return err
	}

	// Package launcher and GPU
	if err := m.packageLauncher(); err != nil {
		return err
	}

	if err := m.packageGPU(); err != nil {
		return err
	}

	if err := m.packageGenericDevicePlugin(); err != nil {
		return err
	}
	if err := m.packageEnvConfig(); err != nil {
		return err
	}

	return nil
}

func (m *Manager) packageModule(mod string) error {
	var distDeployType string
	switch mod {
	case "platform":
		distDeployType = "os-platform"
	case "framework":
		distDeployType = "os-framework"
	}
	modPath := filepath.Join(m.olaresRepoRoot, mod)
	err := filepath.Walk(modPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if !strings.EqualFold(info.Name(), ".olares") {
			return nil
		}

		fmt.Printf("packaging %s ... \n", path)

		// Package user app charts
		chartPath := filepath.Join(path, "config/user/helm-charts")
		// The retired tenant proxy still has Helm metadata, but no chart.
		if path != filepath.Join(m.olaresRepoRoot, "framework/system-server/.olares") {
			if err := util.CopyDirectoryIfExists(chartPath, filepath.Join(m.distPath, "wizard/config/apps")); err != nil {
				return err
			}
		}

		// Package cluster CRDs
		crdPath := filepath.Join(path, "config/cluster/crds")
		if err := util.CopyDirectoryIfExists(crdPath, filepath.Join(m.distPath, "wizard/config/settings/templates/crds")); err != nil {
			return err
		}

		component, err := filepath.Rel(m.olaresRepoRoot, filepath.Dir(path))
		if err != nil {
			return err
		}
		if err := util.CopyDirectoryIfExists(filepath.Join(path, "config/cluster/access"),
			filepath.Join(m.distPath, "wizard/config/traffic-policy-controller/components", component)); err != nil {
			return err
		}

		// Package cluster deployments
		deployPath := filepath.Join(path, "config/cluster/deploy")
		if err := util.CopyDirectoryIfExists(deployPath, filepath.Join(m.distPath, fmt.Sprintf("wizard/config/%s/templates/deploy", distDeployType))); err != nil {
			return err
		}

		return nil
	})

	return err
}

func (m *Manager) packageLinkerd() error {
	src := filepath.Join(m.olaresRepoRoot, "framework/app-gateway/.olares/config/linkerd")
	config := filepath.Join(m.distPath, "wizard/config")
	if err := util.CopyDirectory(src, filepath.Join(config, "linkerd")); err != nil {
		return err
	}
	// Match build/package.sh when a wizard is extracted over a previous release.
	files, err := filepath.Glob(filepath.Join(src, "templates", "linkerd-*.yaml"))
	if err != nil {
		return err
	}
	ignore, err := os.OpenFile(filepath.Join(config, "os-framework/.helmignore"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	for _, file := range files {
		if _, err := fmt.Fprintf(ignore, "\ntemplates/deploy/%s\n", filepath.Base(file)); err != nil {
			ignore.Close()
			return err
		}
	}
	return ignore.Close()
}

func (m *Manager) packageLauncher() error {
	fmt.Println("packaging launcher ...")
	return util.CopyDirectory(
		filepath.Join(m.olaresRepoRoot, "framework/bfl/.olares/config/launcher"),
		filepath.Join(m.distPath, "wizard/config/launcher"),
	)
}

func (m *Manager) packageGPU() error {
	fmt.Println("packaging gpu ...")
	return util.CopyDirectory(
		filepath.Join(m.olaresRepoRoot, "infrastructure/gpu/.olares/config/gpu"),
		filepath.Join(m.distPath, "wizard/config/gpu"),
	)
}

func (m *Manager) packageGenericDevicePlugin() error {
	fmt.Println("packaging generic-device-plugin ...")
	return util.CopyFile(
		filepath.Join(m.olaresRepoRoot, "infrastructure/generic-device-plugin/.olares/generic-device-plugin.yaml"),
		filepath.Join(m.distPath, "wizard/config/generic-device-plugin/generic-device-plugin.yaml"),
	)
}

func (m *Manager) packageEnvConfig() error {
	fmt.Println("packaging env config ...")

	systemEnvSrc := filepath.Join(m.olaresRepoRoot, "build", common.OLARES_SYSTEM_ENV_FILENAME)
	userEnvSrc := filepath.Join(m.olaresRepoRoot, "build", common.OLARES_USER_ENV_FILENAME)

	if err := util.CopyFile(systemEnvSrc, filepath.Join(m.distPath, common.OLARES_SYSTEM_ENV_FILENAME)); err != nil {
		return err
	}
	if err := util.CopyFile(userEnvSrc, filepath.Join(m.distPath, common.OLARES_USER_ENV_FILENAME)); err != nil {
		return err
	}

	return nil
}
