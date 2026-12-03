package cluster

import (
	"context"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/utils"
	ctrl "sigs.k8s.io/controller-runtime"
)

type networkPolicyModule struct {
	common.KubeModule
	wait bool
}

func (m *networkPolicyModule) Init() {
	m.Name = "InstallNetworkPolicyController"
	if m.wait {
		m.Name = "WaitForNetworkPolicyController"
	}
	m.Desc = m.Name
	m.Tasks = []task.Interface{&task.LocalTask{Name: m.Name, Action: &networkPolicyAction{wait: m.wait}}}
}

type networkPolicyAction struct {
	common.KubeAction
	wait bool
}

func (a *networkPolicyAction) Execute(runtime connector.Runtime) error {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if a.wait {
		return utils.WaitForNetworkController(ctx, cfg)
	}
	return utils.InstallNetworkController(ctx, cfg, runtime.GetInstallerDir())
}
