package terminus

import (
	"context"
	"fmt"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	policy "github.com/beclab/Olares/cli/pkg/trafficpolicy"
	"github.com/beclab/Olares/cli/pkg/utils"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Citus creates its credentials during the initial platform release. The
// Linkerd injector is installed by the subsequent framework release. Only
// switch to the dedicated receiver when both prerequisites are available.
func middlewarePrerequisites(ctx context.Context, c client.Reader) (bool, error) {
	var injector apps.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: "os-mesh", Name: "linkerd-proxy-injector"}, &injector); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	if injector.DeletionTimestamp != nil || injector.UID == "" || systemcomponents.AssertDeploymentReady(&injector) != nil {
		return false, nil
	}
	var credentials core.Secret
	if err := c.Get(ctx, client.ObjectKey{Namespace: common.NamespaceOsPlatform, Name: "pgcluster-admin"}, &credentials); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	if credentials.DeletionTimestamp != nil || credentials.UID == "" || len(credentials.Data["user"]) == 0 || len(credentials.Data["password"]) == 0 {
		return false, fmt.Errorf("incomplete Citus bootstrap")
	}
	return true, nil
}

// Start a new budget after Framework. Its Helm deadline must not truncate
// bootstrap, the second Platform release or the five-minute handoff.
func FinishSystemCharts(cfg *rest.Config, pipeline *cache.Cache, platformChart string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	stored, _ := pipeline.Get(policy.Name)
	rollout, ok := stored.(*policy.Rollout)
	if !ok || rollout == nil {
		return fmt.Errorf("missing traffic policy rollout")
	}
	if values := rollout.PlatformValues(); len(values) > 0 {
		c, err := client.New(cfg, client.Options{})
		if err != nil {
			return err
		}
		if err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
			return middlewarePrerequisites(ctx, c)
		}); err != nil {
			return fmt.Errorf("waiting for Citus and the Linkerd injector: %w", err)
		}
		config, settings, err := utils.InitConfig(cfg, common.NamespaceOsPlatform)
		if err != nil {
			return err
		}
		upgradeCtx, stopUpgrade := context.WithTimeout(ctx, 3*time.Minute)
		err = utils.UpgradeCharts(upgradeCtx, config, settings, common.ChartNameOSPlatform, platformChart, "", common.NamespaceOsPlatform, values, true)
		stopUpgrade()
		if err != nil {
			return err
		}
		if err = rollout.WaitForMiddleware(ctx, c); err != nil {
			return fmt.Errorf("waiting for the authenticated middleware receiver: %w", err)
		}
	}
	return CompleteSystemCharts(ctx, cfg, pipeline)
}
