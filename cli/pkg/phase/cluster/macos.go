package cluster

import (
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/module"
	"github.com/beclab/Olares/cli/pkg/kubesphere/plugins"
	"github.com/beclab/Olares/cli/pkg/manifest"
	"github.com/beclab/Olares/cli/pkg/terminus"
)

type macosInstallPhaseBuilder struct {
	runtime     *common.KubeRuntime
	manifestMap manifest.InstallationManifest
}

func (m *macosInstallPhaseBuilder) base() phase {
	mo := []module.Module{
		&plugins.CopyEmbed{},
		&terminus.CheckPreparedModule{Force: true},
		&terminus.WaitTimeSyncModule{},
	}

	return mo
}

func (m *macosInstallPhaseBuilder) installCluster() phase {
	return NewDarwinClusterPhase(m.runtime, m.manifestMap)
}

func (m *macosInstallPhaseBuilder) installTerminus() phase {
	// Offline preinstall (HF cache materialize) only supports Linux; see linux.go.
	return []module.Module{
		&terminus.GetNATGatewayIPModule{},
		&terminus.InstallAccountModule{},
		&terminus.InstallSettingsModule{},
		&terminus.InstallTrafficPolicyModule{},
		&terminus.InstallLinkerdModule{},
		&terminus.InstallOsSystemModule{},
		&terminus.InstallLauncherModule{},
		&terminus.InstallAppsModule{},
	}
}

func (m *macosInstallPhaseBuilder) build() []module.Module {
	return m.base().
		addModule(m.installCluster()...).
		addModule(m.installTerminus()...).
		addModule(&terminus.InstalledModule{}).
		addModule(&terminus.WelcomeModule{})
}
