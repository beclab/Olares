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
	return append(kubeletMemoryClusterTasks(), u.upgraderBase.UpgradeSystemComponents()...)
}

func (u upgrader_1_12_9_20261229) PostUpgradeNode() []task.Interface {
	return append(memoryPolicyNodeTasks(), u.upgraderBase.PostUpgradeNode()...)
}

func init() {
	registerDailyUpgrader(upgrader_1_12_9_20261229{})
}
