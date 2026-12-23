package upgrade

import (
	"fmt"
	"os/exec"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/etcd"
)

type upgrader_1_12_9_20261218 struct{ breakingUpgraderBase }

func (upgrader_1_12_9_20261218) Version() *semver.Version {
	return semver.MustParse("1.12.9-20261218")
}

func regenerateEtcdConfigTask() task.Interface {
	return &task.LocalTask{
		Name:    "RegenerateEtcdConfig",
		Prepare: new(common.OnlyK3s),
		Action:  new(etcd.RegenerateConfig),
	}
}

// Only the server needs the new election settings. Refresh it on the admin
// node after the chart upgrades, then wait for the API before checking apps.
// etcd picks up its environment on the next boot.
func (u upgrader_1_12_9_20261218) PostUpgrade() []task.Interface {
	tasks := []task.Interface{regenerateEtcdConfigTask()}
	if restart := regenerateKubeFilesOnNode(); len(restart) > 0 {
		tasks = append(tasks, restart...)
		tasks = append(tasks, &task.LocalTask{
			Name:   "WaitForK3sKubeletProxy",
			Action: new(waitForK3sKubeletProxy),
			Retry:  15,
			Delay:  2 * time.Second,
		})
	}
	return append(tasks, u.upgraderBase.PostUpgrade()...)
}

// Listing nodes can succeed before the K3s tunnel used by the Calico exec check is ready.
type waitForK3sKubeletProxy struct{ common.KubeAction }

func (*waitForK3sKubeletProxy) Execute(runtime connector.Runtime) error {
	path := "/api/v1/nodes/" + runtime.RemoteHost().GetName() + "/proxy/healthz"
	if out, err := exec.Command(common.CommandKubectl, "--request-timeout=5s", "get", "--raw", path).CombinedOutput(); err != nil {
		return fmt.Errorf("check kubelet proxy: %w: %s", err, out)
	}
	return nil
}

func init() {
	registerDailyUpgrader(upgrader_1_12_9_20261218{})
}
