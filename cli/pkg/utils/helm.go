package utils

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/beclab/Olares/cli/pkg/core/logger"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/pkg/errors"
	"helm.sh/helm/v3/pkg/action"
	helmLoader "helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/downloader"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/client-go/rest"
)

const helmOperationTimeout = 5 * time.Minute

// Config helm client config.
type Config struct {
	ActionCfg *action.Configuration
	Settings  *cli.EnvSettings
}

func debug(format string, v ...interface{}) {
	if false {
		format = fmt.Sprintf("[helm] [debug] %s\n", format)
		logger.Debug(fmt.Sprintf(format, v...))
	}
}

// InitConfig initializes the configuration for executing actions.
func InitConfig(kubeConfig *rest.Config, namespace string) (*action.Configuration, *cli.EnvSettings, error) {
	actionConfig := new(action.Configuration)
	var settings = cli.New()
	helmDriver := os.Getenv("HELM_DRIVER")
	settings.KubeAPIServer = kubeConfig.Host
	settings.KubeToken = kubeConfig.BearerToken
	settings.KubeInsecureSkipTLSVerify = true
	settings.SetNamespace(namespace)
	if err := actionConfig.Init(settings.RESTClientGetter(), namespace, helmDriver, debug); err != nil {
		logger.Error(err, "helm config init error")
		return nil, nil, err
	}

	actionConfig.KubeClient = &trafficGroupHelmClient{Client: actionConfig.KubeClient.(*kube.Client)}
	return actionConfig, settings, nil
}

// InstallCharts installs helm chart using action config and environment settings.
func InstallCharts(ctx context.Context, actionConfig *action.Configuration, settings *cli.EnvSettings,
	appName, chartsName, repoURL, namespace string, vals map[string]interface{}) error {

	instClient := action.NewInstall(actionConfig)
	if namespace == "" {
		instClient.CreateNamespace = false
	} else {
		instClient.CreateNamespace = true
	}
	instClient.Namespace = namespace
	instClient.Timeout = helmOperationTimeout
	var err error
	instClient.PostRenderer, err = newMeshOwnershipRenderer(ctx, actionConfig, appName, namespace)
	if err != nil {
		return err
	}

	if repoURL != "" {
		instClient.RepoURL = repoURL
	}

	r, err := runInstall(ctx, []string{appName, chartsName}, instClient, settings, vals)
	if err != nil {
		// todo uninstall
		// delete failed install
		// do not need delete release, helm will delete it automatically if failed
		// if r != nil {
		// 	deleteCli := hin.newUninstallClient(hin.actionconfig)
		// 	errDel := hin.runUninstall(hin.app.AppName, deleteCli)
		// 	if errDel != nil {
		// 		ctrl.Log.Error(errDel, "delete the app error", "appname", hin.app.AppName, "namespace", hin.app.Namespace)
		// 	}
		// }
		return err
	}
	logReleaseInfo(r)

	return nil
}

// UpgradeCharts upgrades helm chart using action config and environment settings.
func UpgradeCharts(ctx context.Context, actionConfig *action.Configuration, settings *cli.EnvSettings,
	appName, chartName, repoURL, namespace string, vals map[string]interface{}, reuseValue bool) error {
	return upgradeCharts(ctx, actionConfig, settings, appName, chartName, repoURL, namespace, vals, reuseValue, false)
}

func upgradeCharts(ctx context.Context, actionConfig *action.Configuration, settings *cli.EnvSettings,
	appName, chartName, repoURL, namespace string, vals map[string]interface{}, reuseValue, waitReady bool) error {
	client := action.NewUpgrade(actionConfig)
	client.Wait = waitReady
	client.Namespace = namespace
	client.Timeout = helmOperationTimeout
	client.MaxHistory = 10
	var err error
	client.PostRenderer, err = newMeshOwnershipRenderer(ctx, actionConfig, appName, namespace)
	if err != nil {
		return err
	}
	if reuseValue {
		client.ReuseValues = true
	}
	if repoURL != "" {
		client.RepoURL = repoURL
	}
	r, err := runUpgrade(ctx, []string{appName, chartName}, client, settings, vals)
	if err != nil {
		if !errors.Is(err, driver.ErrNoDeployedReleases) {
			return err
		}
		return InstallCharts(ctx, actionConfig, settings, appName, chartName, repoURL, namespace, vals)
	}
	logReleaseUpgrade(r)
	return nil
}

// UpgradeBFLLauncher creates the tenant policies in a separate Helm revision
// before rolling the BFL workload onto the strict Server selector.
func UpgradeBFLLauncher(ctx context.Context, config *rest.Config, cfg *action.Configuration, settings *cli.EnvSettings,
	name, path, namespace string, values map[string]interface{}, reuseValues bool) error {
	// Allow both Helm revisions their operation timeout, plus policy readiness
	// and recovery. The caller can still cancel the launcher upgrade.
	ctx, cancel := context.WithTimeout(ctx, 2*helmOperationTimeout+3*time.Minute)
	defer cancel()
	bfl, ok := values["bfl"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("launcher values are missing bfl settings")
	}
	if err := RecoverLauncherUpgrade(ctx, cfg, name); err != nil {
		return err
	}
	chart, err := helmLoader.Load(path)
	if err != nil {
		return err
	}
	for _, dep := range chart.Metadata.Dependencies {
		if dep.Name != fm.LauncherEnrollmentChart {
			continue
		}
		if err := action.CheckDependencies(chart, chart.Metadata.Dependencies); err != nil {
			return err
		}
		last, err := cfg.Releases.Last(name)
		if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
			return err
		}
		var previousChart string
		if last != nil {
			if last.Chart == nil || last.Chart.Name() == "" {
				return fmt.Errorf("launcher release %s is missing chart metadata", name)
			}
			previousChart = last.Chart.Name()
			previous, _ := last.Config["bfl"].(map[string]interface{})
			for _, key := range []string{"appKey", "appSecret"} {
				if value, ok := previous[key]; ok {
					bfl[key] = value
				}
			}
			values = chartutil.MergeTables(values, last.Config)
		}
		return fm.InstallLauncher(previousChart, func() error {
			enrollment := filepath.Join(path, "charts", fm.LauncherEnrollmentChart)
			if last == nil {
				return InstallCharts(ctx, cfg, settings, name, enrollment, "", namespace, nil)
			}
			return upgradeCharts(ctx, cfg, settings, name, enrollment, "", namespace, nil, false, false)
		}, func() error {
			return WaitForLauncherPolicies(ctx, config, namespace, true)
		}, func() error {
			return upgradeCharts(ctx, cfg, settings, name, path, "", namespace, values, false, true)
		})
	}
	// Older launcher bundles used two phases within the workload chart.
	enforced := false
	previousRelease, err := cfg.Releases.Deployed(name)
	if errors.Is(err, driver.ErrNoDeployedReleases) || errors.Is(err, driver.ErrReleaseNotFound) {
		previousRelease, err = cfg.Releases.Last(name)
		if err == nil && previousRelease.Info.Status != release.StatusFailed {
			return fmt.Errorf("launcher %s has no usable deployed revision", name)
		}
	}
	if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
		return err
	}
	if previousRelease != nil {
		previous, _ := previousRelease.Config["bfl"].(map[string]interface{})
		enforced = previous["enforceAPIMesh"] == true
		reuseValues = true
		// Bootstrap retries must retain the credentials already stored by Helm.
		for _, key := range []string{"appKey", "appSecret"} {
			if _, ok := previous[key]; ok {
				delete(bfl, key)
			}
		}
	}
	_, tenantAPIErr := os.Stat(filepath.Join(path, "templates", "bfl-tenant-api-mtls.yaml"))
	if tenantAPIErr != nil && !os.IsNotExist(tenantAPIErr) {
		return tenantAPIErr
	}
	return stageBFLLauncherMesh(bfl, enforced, reuseValues, func(reuse, waitReady bool) error {
		return upgradeCharts(ctx, cfg, settings, name, path, "", namespace, values, reuse, waitReady)
	}, func() error {
		return WaitForLauncherPolicies(ctx, config, namespace, tenantAPIErr == nil)
	})
}

// UninstallCharts upgrades helm chart using action config.
func UninstallCharts(cfg *action.Configuration, releaseName string) error {
	uninstall := action.NewUninstall(cfg)
	uninstall.KeepHistory = false
	r, err := uninstall.Run(releaseName)
	if err != nil {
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

	return client.RunWithContext(ctx, chartRequested, vals)
}

// ReleaseName returns application release name.
func ReleaseName(appname, owner string) string {
	return fmt.Sprintf("%s-%s", appname, owner)
}

func logReleaseInfo(release *release.Release) {
	logger.Infow("[helm] app installed success",
		"NAME", release.Name,
		"LAST DEPLOYED", release.Info.LastDeployed.Format(time.ANSIC),
		"NAMESPACE", release.Namespace,
		"STATUS", release.Info.Status.String(),
		"REVISION", release.Version)
}

func logUninstallReleaseInfo(release *release.UninstallReleaseResponse) {
	logger.Infow("[helm] app uninstalled success",
		"NAME", release.Release.Name,
		"NAMESPACE", release.Release.Namespace,
		"INFO", release.Info)
}

func logReleaseUpgrade(release *release.Release) {
	logger.Infow("[helm] app upgrade success",
		"NAME", release.Name,
		"LAST DEPLOYED", release.Info.LastDeployed.Format(time.ANSIC),
		"NAMESPACE", release.Namespace,
		"STATUS", release.Info.Status.String(),
		"REVISION", release.Version)
}
