package apiserver

import (
	"context"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/pkg/compute/validation"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/nodememory"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/kube"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/scheme"
	"reflect"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/appinstaller"
	"github.com/beclab/Olares/framework/app-service/pkg/compute"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
)

// prepareResourceConfig renders with the same environment plan already checked by OAC.
func (h *Handler) prepareResourceConfig(ctx context.Context, cfg *appcfg.ApplicationConfig, chartPath string, previous *appcfg.ApplicationConfig, env *apputils.AppEnvPlan) (*apputils.AppEnvPlan, []utils.WorkloadPodTemplate, error) {
	checkPods := previous == nil
	var err error
	resolveResources := cfg.HasAutoResource()
	inspectPlacement := cfg.UsesAccelerator()
	if !resolveResources && !inspectPlacement && !checkPods {
		return env, nil, nil
	}
	if chartPath == "" {
		return nil, nil, fmt.Errorf("cannot resolve workload requirements: chart path is empty")
	}
	var retained map[string][]compute.BindingSelection
	if previous != nil && cfg.HasGPUConsumers() && nodememory.Enabled(ctx) {
		retained, err = compute.RetainedConsumerReplan(ctx, h.ctrlClient, cfg)
		if err != nil {
			return nil, nil, err
		}
	}
	var resources kube.ResourceList
	if len(retained) > 0 {
		resources, err = h.renderConsumerUpgrade(ctx, cfg, previous, chartPath, env, retained)
	} else {
		var values map[string]interface{}
		values, err = appinstaller.BuildAdmissionHelmValues(ctx, h.kubeConfig, cfg, env.Desired, nil)
		if err == nil {
			resources, err = utils.RenderAdmissionResources(ctx, chartPath, cfg.AppName, cfg.Namespace, values, !checkPods)
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("render workload requirements: %w", err)
	}
	if resolveResources {
		totals, err := utils.SumWorkloadResources(resources)
		if err != nil {
			return nil, nil, err
		}
		if err := applyRenderedResources(cfg, totals); err != nil {
			return nil, nil, err
		}
	}
	if inspectPlacement {
		cfg.GPUNodeSelectors, err = compute.RenderedGPUNodeSelectors(cfg, resources)
		if err != nil {
			return nil, nil, err
		}
	}
	if checkPods {
		templates, err := utils.RenderedPodTemplates(resources)
		if err != nil {
			return nil, nil, err
		}
		return env, validation.UnboundPodTemplates(cfg, templates), nil
	}
	return env, nil, nil
}

func applyRenderedResources(cfg *appcfg.ApplicationConfig, totals utils.WorkloadResourceTotals) error {
	backfillAutoResourceMode(cfg, totals)
	resolved, err := cfg.ResolveRequirement(cfg.SelectedGpuType)
	if err != nil {
		return fmt.Errorf("resolve requirement after auto resource backfill: %w", err)
	}
	cfg.Requirement = *resolved
	return nil
}

// backfillAutoResourceMode replaces the auto-compute ("-1") fields of the
// selected resource mode (or every mode when no specific GPU type is selected)
// with the concrete totals summed from the rendered chart. Non-sentinel fields
// are left untouched so manifest-declared values still win.
func backfillAutoResourceMode(appConfig *appcfg.ApplicationConfig, totals utils.WorkloadResourceTotals) {
	// GPU memory is conventionally declared only as a limit; fall back across
	// requests/limits so a sentinel on either side resolves to a usable value.
	gpuReq := totals.RequestsGPUMemBytes
	if gpuReq.IsZero() {
		gpuReq = totals.LimitsGPUMemBytes
	}
	gpuLim := totals.LimitsGPUMemBytes
	if gpuLim.IsZero() {
		gpuLim = totals.RequestsGPUMemBytes
	}

	for i := range appConfig.Accelerator {
		mode := &appConfig.Accelerator[i]
		if appConfig.SelectedGpuType != "" && mode.Mode != appConfig.SelectedGpuType {
			continue
		}
		rr := &mode.ResourceRequirement
		if appcfg.IsAutoResource(rr.RequiredCPU) {
			rr.RequiredCPU = totals.RequestsCPU.String()
		}
		if appcfg.IsAutoResource(rr.LimitedCPU) {
			rr.LimitedCPU = totals.LimitsCPU.String()
		}
		if appcfg.IsAutoResource(rr.RequiredMemory) {
			rr.RequiredMemory = totals.RequestsMemory.String()
		}
		if appcfg.IsAutoResource(rr.LimitedMemory) {
			rr.LimitedMemory = totals.LimitsMemory.String()
		}
		// Already in bytes, the unit requiredGPUMemory / limitedGPUMemory are
		// parsed as, so the total goes in as-is.
		if appcfg.IsAutoResource(rr.RequiredGPU) {
			rr.RequiredGPU = gpuReq.String()
		}
		if appcfg.IsAutoResource(rr.LimitedGPU) {
			rr.LimitedGPU = gpuLim.String()
		}
	}
}

// Use the upgrade action so templates see the next revision, cluster capabilities,
// persisted Helm overrides and target chart defaults exactly as in the worker.
func (h *Handler) renderConsumerUpgrade(ctx context.Context, cfg, previous *appcfg.ApplicationConfig, chartPath string, env *apputils.AppEnvPlan, retained map[string][]compute.BindingSelection) (kube.ResourceList, error) {
	hc, _, err := helm.InitConfig(h.kubeConfig, cfg.Namespace)
	if err != nil {
		return nil, err
	}
	rel, err := hc.Releases.Deployed(cfg.AppName)
	if err != nil {
		return nil, err
	}
	values, err := appinstaller.BuildAdmissionHelmValues(ctx, h.kubeConfig, cfg, env.Desired, rel.Config)
	if err != nil {
		return nil, err
	}
	chart, err := loader.Load(chartPath)
	if err != nil {
		return nil, err
	}
	upgrade := action.NewUpgrade(hc)
	upgrade.Namespace = cfg.Namespace
	upgrade.ResetThenReuseValues = true
	upgrade.DryRun = true
	upgrade.DryRunOption = "server"
	preview, err := upgrade.RunWithContext(ctx, cfg.AppName, chart, values)
	if err != nil {
		return nil, err
	}
	resources, err := utils.ResourceListFromManifest(preview.Manifest)
	if err != nil {
		return nil, err
	}
	before, err := utils.ResourceListFromManifest(rel.Manifest)
	if err != nil {
		return nil, err
	}
	// Provisioning happens later. If its inputs change, an unchanged template
	// alone cannot establish that its embedded credentials will stay the same.
	inputsChanged := !reflect.DeepEqual(cfg.Middleware, previous.Middleware) || !reflect.DeepEqual(appinstaller.ParseAppPermission(cfg.Permission), appinstaller.ParseAppPermission(previous.Permission))
	if err := setUpgradeSurge(cfg, before, resources, retained, inputsChanged); err != nil {
		return nil, err
	}
	return resources, nil
}

func setUpgradeSurge(cfg *appcfg.ApplicationConfig, before, target kube.ResourceList, retained map[string][]compute.BindingSelection, inputsChanged bool) error {
	deployments, err := consumerDeployments(cfg, target)
	if err != nil {
		return err
	}
	previous, err := consumerDeployments(cfg, before)
	if err != nil {
		return err
	}
	cfg.GPUUpgradeSurge = map[string]int32{}
	for name, d := range deployments {
		selections := retained[name]
		old := previous[name]
		if len(selections) == 0 || old == nil || d.Spec.Strategy.Type == appsv1.RecreateDeploymentStrategyType {
			continue
		}
		// Scale can persist the allocated hostname in the old manifest. Compare
		// effective placement for a consumer retaining that same allocation.
		consumer, _ := cfg.GPUConsumer(name)
		mode, _ := cfg.SelectedConsumerMode(consumer)
		if !compute.IsHAMIMode(mode.Mode) && d.Spec.Template.Spec.NodeSelector[corev1.LabelHostname] == "" && old.Spec.Template.Spec.NodeSelector[corev1.LabelHostname] == selections[0].NodeName {
			delete(old.Spec.Template.Spec.NodeSelector, corev1.LabelHostname)
		}
		if !inputsChanged && apiequality.Semantic.DeepEqual(old.Spec.Template, d.Spec.Template) {
			continue
		}
		peak := intstr.FromString("25%")
		if rolling := d.Spec.Strategy.RollingUpdate; rolling != nil && rolling.MaxSurge != nil {
			peak = *rolling.MaxSurge
		}
		replicas := int32(1)
		if d.Spec.Replicas != nil {
			replicas = *d.Spec.Replicas
		}
		extra, err := intstr.GetScaledValueFromIntOrPercent(&peak, int(replicas), true)
		if err != nil {
			return err
		}
		if extra > 0 {
			cfg.GPUUpgradeSurge[name] = int32(min(extra, int(replicas)))
		}
	}
	return nil
}

func consumerDeployments(cfg *appcfg.ApplicationConfig, resources kube.ResourceList) (map[string]*appsv1.Deployment, error) {
	out := map[string]*appsv1.Deployment{}
	for _, r := range resources {
		if r.Object.GetObjectKind().GroupVersionKind().GroupKind() != appsv1.SchemeGroupVersion.WithKind("Deployment").GroupKind() || (r.Namespace != "" && r.Namespace != cfg.Namespace) {
			continue
		}
		if _, ok := cfg.GPUConsumer(r.Name); !ok {
			continue
		}
		var d appsv1.Deployment
		if err := scheme.Scheme.Convert(r.Object, &d, nil); err != nil {
			return nil, err
		}
		out[d.Name] = &d
	}
	return out, nil
}

// lintEnvironmentValues uses the effective values already resolved for admission.
func lintEnvironmentValues(plan *apputils.AppEnvPlan) map[string]interface{} {
	envs := map[string]interface{}{}
	if plan != nil && plan.Desired != nil {
		for _, env := range plan.Desired.Envs {
			envs[env.EnvName] = env.GetEffectiveValue()
		}
	}
	return map[string]interface{}{"olaresEnv": envs}
}
