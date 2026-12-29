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
	"github.com/beclab/Olares/cli/pkg/utils"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
)

type prepareMeshUpgrade struct{ common.KubeAction }

func (p *prepareMeshUpgrade) Execute(rt connector.Runtime) error {
	if enabled, err := terminus.HasTrafficRelease(p.PipelineCache, rt.GetInstallerDir()); err != nil || !enabled {
		return err
	}
	users, admin, err := listUsersToUpgrade()
	if err != nil {
		return err
	}
	if admin == "" {
		return fmt.Errorf("unverified upgrade owner")
	}
	cfg, err := ctrl.GetConfig()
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	ids := map[string]types.UID{}
	for _, u := range users {
		ids[u.Name] = u.UID
	}
	migration := &meshMigration{userSpace: "user-space-" + admin, owner: ids[admin]}
	ns, err := k.CoreV1().Namespaces().Get(ctx, Namespace, meta.GetOptions{})
	if err == nil {
		if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Annotations["access.olares.io/controller-owner"] != terminus.Name {
			return fmt.Errorf("invalid upgrade installation")
		}
		migration.uid = ns.UID
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	if err = migration.VerifyUpgradeTenants(ctx, k, d, ids); err != nil {
		return err
	}
	installer := terminus.InstallTrafficPolicy{KubeAction: p.KubeAction, UpgradeOwner: admin, Tenants: migration.tenants, Workloads: migration.workloads, PreviousInstallation: migration.uid}
	if err = installer.Execute(rt); err != nil {
		return err
	}
	rollout, err := terminus.RequireTrafficRollout(p.PipelineCache)
	if err != nil {
		return err
	}
	migration.uid, migration.image = rollout.Installation()
	if err = migration.InventoryUpgrade(ctx, k); err != nil {
		return err
	}
	p.PipelineCache.Set("mesh-migration", migration)
	return nil
}

func (u *upgradeSystemComponents) upgradeMesh(rt connector.Runtime, cfg *rest.Config, platform string, helm *action.Configuration, settings *cli.EnvSettings) error {
	r, err := terminus.RequireTrafficRollout(u.PipelineCache)
	if err != nil {
		return err
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	values := map[string]any{}
	if err = r.PreparePlatform(ctx, k, "", false, values); err != nil {
		return err
	}
	if err = utils.UpgradeCharts(ctx, helm, settings, common.ChartNameOSPlatform, platform, "", common.NamespaceOsPlatform, values, true); err != nil {
		return err
	}
	if err = r.WaitMiddleware(ctx, k); err != nil {
		return err
	}
	if err = terminus.PrepareMedia(ctx, k); err != nil {
		return err
	}
	dir := path.Join(rt.GetInstallerDir(), "wizard/config/os-framework")
	return upgradeFramework(ctx, u.PipelineCache, dir, values)
}

func finishMeshUpgrade(pipeline *cache.Cache, k kubernetes.Interface) error {
	stored, _ := pipeline.Get("mesh-migration")
	migration, _ := stored.(*meshMigration)
	if migration == nil {
		return fmt.Errorf("missing mesh migration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return migration.FinishUpgrade(ctx, k)
}
