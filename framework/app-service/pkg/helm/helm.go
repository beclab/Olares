package helm

import (
	"context"
	"fmt"
	"helm.sh/helm/v3/pkg/storage/driver"
	"os"
	"time"

	"github.com/pkg/errors"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	helmLoader "helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/downloader"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/release"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
)

// Config helm client config.
type Config struct {
	ActionCfg *action.Configuration
	Settings  *cli.EnvSettings
}

func debug(format string, v ...interface{}) {
	if false {
		format = fmt.Sprintf("[debug] %s\n", format)
		ctrl.Log.Info(fmt.Sprintf(format, v...))
	}
}

// InitConfig initializes the configuration for executing actions.
func InitConfig(kubeConfig *rest.Config, namespace string) (*action.Configuration, *cli.EnvSettings, error) {
	actionConfig := new(action.Configuration)
	var settings = cli.New()
	settings.SetNamespace(namespace)
	helmDriver := os.Getenv("HELM_DRIVER")
	settings.KubeAPIServer = kubeConfig.Host
	// Use the same CA and rotating ServiceAccount token as the reconciler.
	// Do not copy a long-lived controller's initial bearer into Helm flags.
	flags, ok := settings.RESTClientGetter().(*genericclioptions.ConfigFlags)
	if !ok {
		return nil, nil, fmt.Errorf("unexpected Helm Kubernetes client")
	}
	wrap := flags.WrapConfigFn
	flags.WrapConfigFn = func(_ *rest.Config) *rest.Config {
		return wrap(rest.CopyConfig(kubeConfig))
	}

	if err := actionConfig.Init(settings.RESTClientGetter(), namespace, helmDriver, debug); err != nil {
		ctrl.Log.Error(err, "helm config init error")
		return nil, nil, err
	}

	return actionConfig, settings, nil
}

// InstallCharts installs helm chart using action config and environment settings.
func InstallCharts(ctx context.Context, actionConfig *action.Configuration, settings *cli.EnvSettings,
	appName, chartsName, repoURL, namespace string, vals map[string]interface{}) error {
	ctrl.Log.Info("helm action config", "reachable", actionConfig.KubeClient.IsReachable())
	instClient := action.NewInstall(actionConfig)
	instClient.CreateNamespace = true
	instClient.Namespace = namespace
	instClient.Timeout = 300 * time.Second

	if repoURL != "" {
		instClient.RepoURL = repoURL
	}

	r, err := runInstall(ctx, []string{appName, chartsName}, instClient, settings, vals)
	if err != nil {
		// delete failed install
		// do not need delete release, helm will delete it automatically if failed
		// if r != nil {
		// 	deleteCli := hin.newUninstallClient(hin.actionconfig)
		// 	errDel := hin.runUninstall(hin.app.AppName, deleteCli)
		// 	if errDel != nil {
		// 		ctrl.Log.Error(errDel, "delete the app error", "appname", hin.app.AppName, "namespace", hin.app.Namespace)
		// 	}
		// }
		ctrl.Log.Error(err, "helm install error", "appName", appName, "chartsName", chartsName, "namespace", namespace)
		return err
	}
	logReleaseInfo(r)

	return nil
}

// ValuesReuseMode selects how helm upgrade merges previous release values
// with the new chart defaults.
type ValuesReuseMode int

const (
	// NoReuseValues discards previous release values; only the supplied vals
	// and the new chart defaults are used.
	NoReuseValues ValuesReuseMode = iota
	// ReuseValues keeps the previous release's computed values and merges
	// supplied vals on top. Chart default changes are NOT picked up.
	ReuseValues
	// ResetThenReuseValues resets to the new chart's built-in defaults, then
	// overlays the previous release's user-supplied values and the new vals.
	// Suitable for version/image/template upgrades that should absorb chart
	// default changes while preserving prior overrides.
	ResetThenReuseValues
)

// UpgradeCharts upgrades helm chart using action config and environment settings.
func UpgradeCharts(ctx context.Context, actionConfig *action.Configuration, settings *cli.EnvSettings,
	appName, chartName, repoURL, namespace string, vals map[string]interface{}, mode ValuesReuseMode) error {
	ctrl.Log.Info("helm action config", "reachable", actionConfig.KubeClient.IsReachable())
	client := action.NewUpgrade(actionConfig)
	client.Namespace = namespace
	client.Timeout = 300 * time.Second
	client.MaxHistory = 10
	client.Recreate = false
	// Do not use Atomic, this could cause helm wait all resource ready.
	//client.Atomic = true
	switch mode {
	case ReuseValues:
		client.ReuseValues = true
	case ResetThenReuseValues:
		client.ResetThenReuseValues = true
	}
	if repoURL != "" {
		client.RepoURL = repoURL
	}
	if err := reclaimPendingRelease(actionConfig, appName); err != nil {
		return err
	}
	r, err := runUpgrade(ctx, []string{appName, chartName}, client, settings, vals)
	if err != nil {
		return err
	}
	logReleaseUpgrade(r)
	return nil
}

// UpgradeReleaseCharts applies values to an existing release using the chart
// stored in that release. Unlike UpgradeCharts, it never reads a chart from
// disk or a repository.
func UpgradeReleaseCharts(ctx context.Context, actionConfig *action.Configuration,
	appName, namespace string, releaseChart *chart.Chart, vals map[string]interface{}) error {
	return UpgradeReleaseChartsWithRenderer(ctx, actionConfig, appName, namespace, releaseChart, vals, nil)
}

func UpgradeReleaseChartsWithRenderer(ctx context.Context, actionConfig *action.Configuration,
	appName, namespace string, releaseChart *chart.Chart, vals map[string]interface{}, renderer postrender.PostRenderer) error {
	if releaseChart == nil {
		return errors.Errorf("no chart on current release of %s", appName)
	}
	ctrl.Log.Info("helm action config", "reachable", actionConfig.KubeClient.IsReachable())
	client := action.NewUpgrade(actionConfig)
	client.Namespace = namespace
	client.Timeout = 300 * time.Second
	client.MaxHistory = 10
	client.Recreate = false
	client.ReuseValues = true
	client.PostRenderer = releaseRenderer(namespace, appName, renderer)

	if err := reclaimPendingRelease(actionConfig, appName); err != nil {
		return err
	}
	r, err := client.RunWithContext(ctx, appName, releaseChart, vals)
	if err != nil {
		return err
	}
	logReleaseUpgrade(r)
	return nil
}

// UninstallCharts upgrades helm chart using action config.
func UninstallCharts(cfg *action.Configuration, releaseName string) error {
	uninstall := action.NewUninstall(cfg)
	uninstall.KeepHistory = false
	r, err := uninstall.Run(releaseName)
	if err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) {
			return nil
		}
		if r != nil && r.Release != nil && r.Release.Info != nil &&
			r.Release.Info.Status == release.StatusUninstalled {
			return nil
		}
		return err
	}
	logUninstallReleaseInfo(r)
	return nil
}

// RollbackCharts rollback helm chart using action config.
func RollbackCharts(cfg *action.Configuration, releaseName string) error {
	rollback := action.NewRollback(cfg)
	err := rollback.Run(releaseName)
	if err != nil {
		return err
	}
	return nil
}

// reclaimPendingRelease relies on app-service being the only Helm writer and
// running one workload per release at a time: a pending-upgrade revision seen
// here was left by an upgrade that died mid-flight, not one still running.
func reclaimPendingRelease(cfg *action.Configuration, releaseName string) error {
	rel, err := cfg.Releases.Last(releaseName)
	if err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) {
			return nil
		}
		return err
	}
	if rel.Info.Status != release.StatusPendingUpgrade {
		return nil
	}
	rel.SetStatus(release.StatusFailed, "stale pending-upgrade reclaimed by app-service")
	if err := cfg.Releases.Update(rel); err != nil {
		return errors.Wrapf(err, "mark stale pending-upgrade revision %d of %s failed", rel.Version, releaseName)
	}
	ctrl.Log.Info("reclaimed stale pending-upgrade helm release", "release", releaseName, "revision", rel.Version)
	return nil
}

func runUpgrade(ctx context.Context, args []string, client *action.Upgrade, settings *cli.EnvSettings, vals map[string]interface{}) (*release.Release, error) {
	if client.Version == "" && client.Devel {
		client.Version = ">0.0.0-0"
	}
	cp, err := client.ChartPathOptions.LocateChart(args[1], settings)
	if err != nil {
		return nil, err
	}
	p := getter.All(settings)

	chartRequested, err := helmLoader.Load(cp)
	if err != nil {
		return nil, err
	}

	if req := chartRequested.Metadata.Dependencies; req != nil {
		if err := action.CheckDependencies(chartRequested, req); err != nil {
			if client.DependencyUpdate {
				man := &downloader.Manager{
					ChartPath:        cp,
					Keyring:          client.ChartPathOptions.Keyring,
					SkipUpdate:       false,
					Getters:          p,
					RepositoryConfig: settings.RepositoryConfig,
					RepositoryCache:  settings.RepositoryCache,
					Debug:            settings.Debug,
				}
				if err := man.Update(); err != nil {
					return nil, err
				}
				// Reload the chart with the updated Chart.lock file.
				if chartRequested, err = helmLoader.Load(cp); err != nil {
					return nil, errors.Wrap(err, "failed reloading chart after repo update")
				}
			} else {
				return nil, err
			}
		}
	}
	client.PostRenderer = releaseRenderer(client.Namespace, args[0], client.PostRenderer)
	return client.RunWithContext(ctx, args[0], chartRequested, vals)

}

func runInstall(ctx context.Context, args []string, client *action.Install, settings *cli.EnvSettings, vals map[string]interface{}) (*release.Release, error) {
	if client.Version == "" && client.Devel {
		client.Version = ">0.0.0-0"
	}

	name, c, err := client.NameAndChart(args)
	if err != nil {
		return nil, err
	}
	client.ReleaseName = name

	cp, err := client.ChartPathOptions.LocateChart(c, settings)
	if err != nil {
		return nil, err
	}

	p := getter.All(settings)
	// Check chart dependencies to make sure all are present in /charts
	chartRequested, err := helmLoader.Load(cp)
	if err != nil {
		return nil, err
	}

	if req := chartRequested.Metadata.Dependencies; req != nil {
		if err := action.CheckDependencies(chartRequested, req); err != nil {
			if client.DependencyUpdate {
				man := &downloader.Manager{
					ChartPath:        cp,
					Keyring:          client.ChartPathOptions.Keyring,
					SkipUpdate:       false,
					Getters:          p,
					RepositoryConfig: settings.RepositoryConfig,
					RepositoryCache:  settings.RepositoryCache,
					Debug:            settings.Debug,
				}
				if err := man.Update(); err != nil {
					return nil, err
				}
				// Reload the chart with the updated Chart.lock file.
				if chartRequested, err = helmLoader.Load(cp); err != nil {
					return nil, errors.Wrap(err, "failed reloading chart after repo update")
				}
			} else {
				return nil, err
			}
		}
	}

	client.PostRenderer = releaseRenderer(client.Namespace, name, client.PostRenderer)
	return client.RunWithContext(ctx, chartRequested, vals)
}

// ReleaseName returns application release name.
func ReleaseName(appname, owner string) string {
	return fmt.Sprintf("%s-%s", appname, owner)
}

func logReleaseInfo(release *release.Release) {
	ctrl.Log.Info("app installed success",
		"NAME", release.Name,
		"LAST DEPLOYED", release.Info.LastDeployed.Format(time.ANSIC),
		"NAMESPACE", release.Namespace,
		"STATUS", release.Info.Status.String(),
		"REVISION", release.Version)
}

func logUninstallReleaseInfo(release *release.UninstallReleaseResponse) {
	ctrl.Log.Info("app uninstalled success",
		"NAME", release.Release.Name,
		"NAMESPACE", release.Release.Namespace,
		"INFO", release.Info)
}

func logReleaseUpgrade(release *release.Release) {
	ctrl.Log.Info("app upgrade success",
		"NAME", release.Name,
		"LAST DEPLOYED", release.Info.LastDeployed.Format(time.ANSIC),
		"NAMESPACE", release.Namespace,
		"STATUS", release.Info.Status.String(),
		"REVISION", release.Version)
}
