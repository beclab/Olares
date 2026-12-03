package upgrade

import (
	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/core/task"
)

type upgrader_1_12_10_20261202 struct {
	breakingUpgraderBase
}

func (u upgrader_1_12_10_20261202) Version() *semver.Version {
	return semver.MustParse("1.12.10-20261202")
}

func (u upgrader_1_12_10_20261202) UpgradeSystemComponents() []task.Interface {
	tasks := make([]task.Interface, 0)
	tasks = append(tasks, upgradeNodeExporter()...)
	tasks = append(tasks, u.upgraderBase.UpgradeSystemComponents()...)

	return tasks
}

func init() {
	registerDailyUpgrader(upgrader_1_12_10_20261202{})
}
