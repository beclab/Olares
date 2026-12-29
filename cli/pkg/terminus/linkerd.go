package terminus

import (
	"context"
	"fmt"
	"path"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/linkerd"
	"github.com/beclab/Olares/cli/pkg/utils"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type InstallLinkerdModule struct{ common.KubeModule }

func (m *InstallLinkerdModule) Init() {
	m.Name = "InstallLinkerd"
	m.Tasks = []task.Interface{&task.LocalTask{Name: m.Name, Action: new(InstallLinkerd), Retry: 3, Delay: 15 * time.Second}}
}

type InstallLinkerd struct {
	common.KubeAction
}

func (t *InstallLinkerd) Execute(runtime connector.Runtime) error {
	if _, err := RequireTrafficRollout(t.PipelineCache); err != nil {
		return err
	}
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	c, err := client.New(cfg, client.Options{})
	if err != nil {
		return err
	}
	mesh, _, err := utils.InitConfig(cfg, linkerd.Namespace)
	if err != nil {
		return err
	}
	if err := linkerd.WaitForWriter(context.Background(), c); err != nil {
		return err
	}
	dir := path.Join(runtime.GetInstallerDir(), "wizard", "config")
	if err := linkerd.Install(context.Background(), c, mesh, dir); err != nil {
		return err
	}
	t.PipelineCache.Set(linkerd.Name, true)
	return nil
}

func RequireLinkerd(pipeline *cache.Cache) error {
	if ready, _ := pipeline.GetMustBool(linkerd.Name); !ready {
		return fmt.Errorf("Linkerd installation has not completed")
	}
	return nil
}
