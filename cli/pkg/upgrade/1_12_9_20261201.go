package upgrade

import (
	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/core/task"
)

type upgrader_1_12_9_20261201 struct{ breakingUpgraderBase }

func (u upgrader_1_12_9_20261201) Version() *semver.Version {
	return semver.MustParse("1.12.9-20261201")
}

func (u upgrader_1_12_9_20261201) PrepareForUpgrade() []task.Interface {
	return append(u.upgraderBase.PrepareForUpgrade(), applyGPUBindingCRDTask())
}

func init() {
	registerDailyUpgrader(upgrader_1_12_9_20261201{})
}
