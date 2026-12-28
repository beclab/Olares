package upgrade

import (
	"context"
	"fmt"
	"path"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/terminus"
	"github.com/beclab/Olares/cli/pkg/trafficpolicy"
	"github.com/beclab/Olares/cli/pkg/utils"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type prepareMeshUpgrade struct{ common.KubeAction }

func meshRelease(rt connector.Runtime) (bool, error) {
	return terminus.HasTrafficRelease(rt.GetInstallerDir())
}
func (p *prepareMeshUpgrade) Execute(rt connector.Runtime) error {
	if enabled, err := meshRelease(rt); err != nil || !enabled {
		return err
	}
	users, admin, err := listUsersToUpgrade()
	if err != nil {
		return err
	}
	if admin == "" {
		return fmt.Errorf("unverified upgrade owner")
	}
	installer := terminus.InstallTrafficPolicy{KubeAction: p.KubeAction, UpgradeOwner: admin, Tenants: map[string]types.UID{}}
	for _, u := range users {
		installer.Tenants[u.Name] = u.UID
	}
	return installer.Execute(rt)
}

func migration(pipeline *cache.Cache) (*trafficpolicy.Rollout, error) {
	v, _ := pipeline.Get(trafficpolicy.Name)
	r, _ := v.(*trafficpolicy.Rollout)
	if r == nil {
		return nil, fmt.Errorf("missing verified mesh upgrade")
	}
	return r, nil
}

func (u *upgradeSystemComponents) upgradeMesh(rt connector.Runtime, cfg *rest.Config, platform string, helm *action.Configuration, settings *cli.EnvSettings) error {
	r, err := migration(u.PipelineCache)
	if err != nil {
		return err
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	d, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	values := map[string]any{}
	if err = r.Platform(ctx, k, "", false, values); err != nil {
		return err
	}
	if err = utils.UpgradeCharts(ctx, helm, settings, common.ChartNameOSPlatform, platform, "", common.NamespaceOsPlatform, values, true); err != nil {
		return err
	}
	if err = r.WaitMiddleware(ctx, k); err != nil {
		return err
	}
	if err = trafficpolicy.PrepareMedia(ctx, k); err != nil {
		return err
	}
	dir := path.Join(rt.GetInstallerDir(), "wizard/config/os-framework")
	if err = upgradeFramework(ctx, u.PipelineCache, dir, values); err != nil {
		return err
	}
	return r.PublishReceivers(ctx, k, d)
}

func upgradeMeshProxy(pipeline *cache.Cache) error {
	r, err := migration(pipeline)
	if err != nil {
		return err
	}
	k, err := kubeClientFromRuntime()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return r.UpgradeProxy(ctx, k)
}

func finishMeshUpgrade(pipeline *cache.Cache, k kubernetes.Interface) error {
	r, err := migration(pipeline)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return r.FinishUpgrade(ctx, k)
}
