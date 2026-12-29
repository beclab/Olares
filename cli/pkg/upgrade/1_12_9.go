package upgrade

import (
	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/version"
)

var version_1_12_9 = semver.MustParse("1.12.9")

type upgrader_1_12_9 struct {
	breakingUpgraderBase
}

func (u upgrader_1_12_9) Version() *semver.Version {
	cliVersion, err := semver.NewVersion(version.VERSION)
	if err != nil {
		return version_1_12_9
	}
	if samePatchLevelVersion(version_1_12_9, cliVersion) && getReleaseLineOfVersion(cliVersion) == mainLine {
		return cliVersion
	}
	return version_1_12_9
}

func (u upgrader_1_12_9) AddedBreakingChange() bool {
	if u.Version().Equal(version_1_12_9) {
		return true
	}
	return false
}

func (u upgrader_1_12_9) PreUpgradeNode() []task.Interface {
	tasks := append(juiceFSXattrTasks(), migrateNvidiaContainerToolkit()...)
	return append(tasks, u.upgraderBase.PreUpgradeNode()...)
}

func (u upgrader_1_12_9) PrepareForUpgrade() []task.Interface {
	return append(u.upgraderBase.PrepareForUpgrade(), applyGPUBindingCRDTask())
}

func (u upgrader_1_12_9) UpgradeSystemComponents() []task.Interface {
	tasks := upgradePrometheus()
	tasks = append(tasks, memoryPolicyClusterTasks()...)
	tasks = append(tasks, regenerateEtcdConfigTask())
	tasks = append(tasks, upgradeNodeExporter()...)
	tasks = append(tasks, notificationTask(false))
	tasks = append(tasks, u.upgraderBase.systemComponentTasks(autheliaReadyTask(), notificationTask(true))...)
	tasks = append(tasks, fixedMACTasks()...)
	tasks = append(tasks, migrateIntelDGPUToHAMITasks()...)
	return tasks
}

// Apply host settings on each upgraded node.
func (u upgrader_1_12_9) PostUpgradeNode() []task.Interface {
	tasks := append(memoryPolicyNodeTasks(), hostLogrotateTask())
	return append(tasks, u.upgraderBase.PostUpgradeNode()...)
}

// The device migration runs once every component, including each user's
// Settings, is up again.
func (u upgrader_1_12_9) PostUpgrade() []task.Interface {
	return append(u.upgraderBase.PostUpgrade(), deviceMigrationTasks()...)
}

func init() {
	registerMainUpgrader(upgrader_1_12_9{})
}
