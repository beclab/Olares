package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/beclab/Olares/cli/pkg/bootstrap/trafficpolicy/releasefiles"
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
	buildTemplate := filepath.Join(m.olaresRepoRoot, "build/base-package")
	if _, err := releasefiles.Read(buildTemplate); err != nil {
		return err
	}
	// The package inventory is closed. Never merge removed services from
	// an older Wizard or follow a destination link into the source tree.
	if err := m.clearTrafficOutput(buildTemplate); err != nil {
		return err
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

	if _, err := releasefiles.Read(m.distPath); err != nil {
		return err
	}

	// Package modules
	for _, mod := range modules {
		if err := m.packageModule(mod); err != nil {
			return err
		}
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

func (m *Manager) clearTrafficOutput(source string) error {
	for _, rel := range []string{"wizard", "wizard/config", "wizard/config/traffic-policy"} {
		dir := filepath.Join(m.distPath, rel)
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		input, err := os.Stat(filepath.Join(source, rel))
		if err != nil {
			return err
		}
		if !info.IsDir() || os.SameFile(info, input) {
			return fmt.Errorf("unsafe traffic distribution path %s", dir)
		}
	}
	return util.RemoveDir(filepath.Join(m.distPath, "wizard/config/traffic-policy"))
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
		if err := util.CopyDirectoryIfExists(chartPath, filepath.Join(m.distPath, "wizard/config/apps")); err != nil {
			return err
		}

		// Package cluster CRDs
		crdPath := filepath.Join(path, "config/cluster/crds")
		if err := util.CopyDirectoryIfExists(crdPath, filepath.Join(m.distPath, "wizard/config/settings/templates/crds")); err != nil {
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
