package upgrade

import (
	"context"
	"fmt"
	"path"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/linkerd"
	"github.com/beclab/Olares/cli/pkg/terminus"
	"github.com/beclab/Olares/cli/pkg/utils"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type upgradeLinkerd struct{ common.KubeAction }

type frameworkUpgrade struct {
	session  *linkerd.Session
	settings *cli.EnvSettings
}

func (u *upgradeLinkerd) Execute(runtime connector.Runtime) error {
	if enabled, err := terminus.HasTrafficRelease(u.PipelineCache, runtime.GetInstallerDir()); err != nil || !enabled {
		return err
	}
	u.PipelineCache.Delete(linkerd.Name)
	if _, err := terminus.RequireTrafficRollout(u.PipelineCache); err != nil {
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
	system, settings, err := utils.InitConfig(cfg, common.NamespaceOsFramework)
	if err != nil {
		return err
	}
	if err := linkerd.WaitForWriter(context.Background(), c); err != nil {
		return err
	}
	dir := path.Join(runtime.GetInstallerDir(), "wizard", "config")
	session, err := linkerd.Upgrade(context.Background(), c, mesh, system, dir)
	if err != nil {
		return err
	}
	u.PipelineCache.Set(linkerd.Name, frameworkUpgrade{session, settings})
	return nil
}

func upgradeFramework(ctx context.Context, pipeline *cache.Cache, dir string, values map[string]any) error {
	value, _ := pipeline.Get(linkerd.Name)
	fw, ok := value.(frameworkUpgrade)
	if !ok {
		return fmt.Errorf("Linkerd upgrade has not completed")
	}
	return fw.session.WithFramework(ctx, func(ctx context.Context, cfg *action.Configuration) error {
		return utils.UpgradeCharts(ctx, cfg, fw.settings, common.ChartNameOSFramework, dir, "", common.NamespaceOsFramework, values, true)
	})
}
