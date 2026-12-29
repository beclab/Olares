package upgrade

import (
	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/core/task"
)

type upgrader_1_12_9_20261229 struct{ breakingUpgraderBase }

func (upgrader_1_12_9_20261229) Version() *semver.Version {
	return semver.MustParse("1.12.9-20261229")
}

func (u upgrader_1_12_9_20261229) UpgradeSystemComponents() []task.Interface {
	return u.upgraderBase.systemComponentTasks(autheliaReadyTask())
}

func (u upgrader_1_12_9_20261229) PostUpgrade() []task.Interface {
	return append(u.upgraderBase.PostUpgrade(), deviceMigrationTasks()...)
}

func init() {
	registerDailyUpgrader(upgrader_1_12_9_20261229{})
}
