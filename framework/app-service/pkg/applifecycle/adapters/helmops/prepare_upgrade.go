package helmops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"
	"os"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/ports"
	"github.com/beclab/Olares/framework/app-service/pkg/compute"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// PrepareUpgrade runs the pre-helm half of upgrading_app.go:exec:
// GetDeployedReleaseVersion + version guard, then GetAppConfig or
// GetIndexAndDownloadChart. The fetched config is patched back onto
// AM.Spec.Config so the following image-pull and helm-upgrade phases
// see the new refs.
//
// RepoURL / chart-version annotations empty means the HTTP handler
// already wrote Spec.Config and there is nothing to refresh — the
// call succeeds so handler tests and retries without those
// annotations still proceed.
func (o *Ops) PrepareUpgrade(ctx context.Context, req ports.WorkloadRequest) ports.WorkloadResult {
	if req.AM == nil {
		return ports.WorkloadResult{Err: fmt.Errorf("helmops: PrepareUpgrade: AM is nil")}
	}
	if err := o.guardUpgradeVersion(ctx, req); err != nil {
		return ports.WorkloadResult{LandedReason: "DowngradeNotAllowed", Err: err}
	}
	// New submissions defer environment and binding writes until their operation is durable.
	if digest, ok := req.AM.Annotations[api.AppUpgradeEnvDigestKey]; ok {
		if err := o.applyUpgradeInputs(ctx, req, digest); err != nil {
			return ports.WorkloadResult{LandedReason: "UpgradePreparationFailed", Err: err}
		}
	}
	if err := o.refreshUpgradeChart(ctx, req); err != nil {
		return ports.WorkloadResult{LandedReason: "UpgradeChartFetchFailed", Err: err}
	}
	return ports.WorkloadResult{}
}

func (o *Ops) applyUpgradeInputs(ctx context.Context, req ports.WorkloadRequest, expected string) error {
	cfg, err := resolveAppCfg(req)
	if err != nil {
		return err
	}
	env, err := o.applyAdmittedEnv(ctx, cfg, expected)
	if err != nil {
		return err
	}
	if cfg.HasGPUConsumers() {
		var previous *appcfg.ApplicationConfig
		if data := req.AM.Annotations[api.AppPreUpgradeConfigKey]; data != "" {
			previous = &appcfg.ApplicationConfig{}
			if err := json.Unmarshal([]byte(data), previous); err != nil {
				return errors.Join(err, env.Restore(ctx, o.c))
			}
		}
		if err := compute.ReconcileConsumerUpgradeBindings(o.admissionSample(ctx), o.c, o.upgradeReader, previous, cfg, false); err != nil {
			return errors.Join(err, env.Restore(ctx, o.c))
		}
	}
	return nil
}

func (o *Ops) applyAdmittedEnv(ctx context.Context, cfg *appcfg.ApplicationConfig, expected string) (*apputils.AppEnvPlan, error) {
	var plan *apputils.AppEnvPlan
	err := retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		var err error
		plan, err = apputils.PlanAppEnv(ctx, o.upgradeReader, cfg)
		if err != nil {
			return err
		}
		digest, err := plan.Digest()
		if err != nil {
			return err
		}
		if digest != expected {
			return errors.New("application environment changed after upgrade admission; retry the upgrade")
		}
		return plan.Apply(ctx, o.c)
	})
	return plan, err
}

func (o *Ops) guardUpgradeVersion(ctx context.Context, req ports.WorkloadRequest) error {
	version := ""
	if req.AM.Annotations != nil {
		version = req.AM.Annotations[api.AppTargetChartVersionKey]
	}
	if version == "" {
		return nil
	}
	ns := req.Namespace
	if ns == "" {
		ns = req.AM.Spec.AppNamespace
	}
	deployed, _, err := o.GetDeployedVersion(ctx, ns, req.AM.Spec.AppName)
	if err != nil {
		return err
	}
	if !utils.MatchVersion(version, ">= "+deployed) {
		return errors.New("upgrade version should great than deployed version")
	}
	return nil
}

func (o *Ops) refreshUpgradeChart(ctx context.Context, req ports.WorkloadRequest) error {
	if req.AM.Annotations == nil {
		return nil
	}
	repoURL := req.AM.Annotations[api.AppRepoURLKey]
	if repoURL == "" {
		return nil
	}
	version := req.AM.Annotations[api.AppTargetChartVersionKey]
	token := resolveToken(req)
	marketSource := appcfg.GetMarketSource(req.AM)
	kubeConfig, err := resolveKubeConfig(req, o.kubeConfig)
	if err != nil {
		return err
	}
	admin, err := kubesphere.GetAdminUsername(ctx, kubeConfig)
	if err != nil {
		return err
	}
	isAdmin, err := kubesphere.IsAdmin(ctx, kubeConfig, req.AM.Spec.AppOwner)
	if err != nil {
		return err
	}
	if isAdmin {
		admin = req.AM.Spec.AppOwner
	}
	rawAppName := req.AM.Spec.RawAppName
	if rawAppName == "" {
		rawAppName = req.AM.Spec.AppName
	}
	opts := &apputils.ConfigOptions{
		App:          req.AM.Spec.AppName,
		Owner:        req.AM.Spec.AppOwner,
		RawAppName:   rawAppName,
		RepoURL:      repoURL,
		Version:      version,
		Token:        token,
		Admin:        admin,
		MarketSource: marketSource,
		IsAdmin:      isAdmin,
	}
	if userspace.IsSysApp(rawAppName) {
		// System apps are re-downloaded here (their Spec.Config is not
		// refreshed from the chart). Point ChartsName at the fresh
		// download so helm upgrade renders it rather than whatever an
		// older path holds.
		opts.ChartURL = req.AM.Annotations[api.AppChartURLKey]
		opts.ChartDigest = req.AM.Annotations[api.AppChartDigestKey]
		chartPath, err := apputils.GetIndexAndDownloadChart(ctx, opts)
		if err != nil {
			return err
		}
		cfg, cfgErr := resolveAppCfg(req)
		if cfgErr != nil || cfg.ChartsName == chartPath {
			// No stored config to repoint (earlier releases did not
			// need one here either).
			return nil
		}
		cfg.ChartsName = chartPath
		return o.patchSpecConfig(ctx, req, cfg)
	}
	cfg, err := resolveAppCfg(req)
	if err != nil {
		return err
	}
	opts.SelectedGpu = cfg.SelectedGpuType
	// Keep the chart owner: it selects X-Market-User for a re-download
	// (clones, uploads) and GetAppConfig copies it into the refreshed config.
	opts.ChartOwner = cfg.ChartOwner
	// Read the chart the upgrade handler downloaded and recorded as
	// ChartsName. AMs written by earlier releases carry the legacy flat
	// path there, which still resolves. If the directory is gone (cache
	// pruned, node rebuilt), download the target version again instead of
	// failing the upgrade.
	if chartDirExists(cfg.ChartsName) {
		opts.ChartPath = cfg.ChartsName
	} else {
		if opts.Version == "" {
			opts.Version = cfg.Version
		}
		opts.ChartURL = req.AM.Annotations[api.AppChartURLKey]
		opts.ChartDigest = req.AM.Annotations[api.AppChartDigestKey]
		opts.NeedDownloadChart = true
	}
	appConfig, _, err := apputils.GetAppConfig(ctx, opts)
	if err != nil {
		return err
	}
	appConfig.Ports = cfg.Ports
	appConfig.TailScale = cfg.TailScale
	appConfig.SelectedGpuTypes = cfg.SelectedGpuTypes
	if appConfig.Version == cfg.Version {
		appConfig.GPUNodeSelectors = cfg.GPUNodeSelectors
		appConfig.GPUUpgradeSurge = cfg.GPUUpgradeSurge
	}
	// The submission already rendered automatic resource fields with the selected AppEnv.
	// Re-reading the manifest for image references reintroduces its raw "-1" fields.
	if appConfig.Version == cfg.Version && appConfig.HasAutoResource() {
		appConfig.Accelerator = cfg.Accelerator
		appConfig.Requirement = cfg.Requirement
	}
	return o.patchSpecConfig(ctx, req, appConfig)
}

func chartDirExists(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func (o *Ops) patchSpecConfig(ctx context.Context, req ports.WorkloadRequest, cfg *appcfg.ApplicationConfig) error {
	updated, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	cp := req.AM.DeepCopy()
	cp.Spec.Config = string(updated)
	return o.c.Patch(ctx, cp, client.MergeFrom(req.AM))
}
