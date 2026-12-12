package helm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/launcher"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/client-go/rest"
)

var ErrLauncherPending = launcher.ErrLauncherPending

func WaitForDirectAuth(ctx context.Context, config *rest.Config, space string) error {
	return observation.WaitTenant(ctx, config, "direct-auth", space)
}
func WaitForTenantActivationPolicies(ctx context.Context, config *rest.Config, space string) error {
	return observation.WaitTenant(ctx, config, "tenant-activation", space)
}
func WaitForLauncherPolicies(ctx context.Context, config *rest.Config, space string, tenantAPI bool) error {
	check := "launcher"
	if tenantAPI {
		check = "launcher-api"
	}
	return observation.WaitTenant(ctx, config, check, space)
}

// RecoverLauncherUpgrade reconciles an abandoned, equivalent pending upgrade.
// Never undo manifests or values from a different revision automatically.
func RecoverLauncherUpgrade(ctx context.Context, cfg *action.Configuration, name string) error {
	latest, err := cfg.Releases.Last(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil
	}
	if err != nil || !latest.Info.Status.IsPending() {
		return err
	}
	deployed, err := cfg.Releases.Deployed(name)
	if err != nil && !errors.Is(err, driver.ErrNoDeployedReleases) {
		return err
	}
	if !recoverableLauncherUpgrade(latest, deployed, time.Now()) {
		return fmt.Errorf("%w: launcher %s revision %d is %s", ErrLauncherPending, name, latest.Version, latest.Info.Status)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The recovered revision is equivalent to the deployed revision; rollback
	// creates a new Helm revision without removing live resources or storage.
	rollback := action.NewRollback(cfg)
	rollback.Version = deployed.Version
	rollback.DisableHooks = true
	rollback.Wait = true
	rollback.Timeout = time.Minute
	if err := rollback.Run(name); err != nil {
		return fmt.Errorf("recover launcher %s revision %d: %w", name, latest.Version, err)
	}
	return nil
}

func recoverableLauncherUpgrade(latest, deployed *release.Release, now time.Time) bool {
	return deployed != nil && latest.Info.Status == release.StatusPendingUpgrade &&
		!latest.Info.LastDeployed.IsZero() && now.Sub(latest.Info.LastDeployed.Time) >= 15*time.Minute &&
		latest.Version == deployed.Version+1 && latest.Manifest == deployed.Manifest &&
		reflect.DeepEqual(latest.Config, deployed.Config)
}
