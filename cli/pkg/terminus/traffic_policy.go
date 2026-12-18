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
	policy "github.com/beclab/Olares/cli/pkg/trafficpolicy"
	"github.com/beclab/Olares/cli/pkg/utils"
	"helm.sh/helm/v3/pkg/chart/loader"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
)

type InstallTrafficPolicyModule struct {
	common.KubeModule
}
type InstallTrafficPolicy struct {
	common.KubeAction
}

func (m *InstallTrafficPolicyModule) Init() {
	m.Name = "InstallTrafficPolicy"
	m.Tasks = []task.Interface{&task.LocalTask{Name: m.Name, Action: new(InstallTrafficPolicy)}}
}

func (t *InstallTrafficPolicy) Execute(runtime connector.Runtime) error {
	dir := path.Join(runtime.GetInstallerDir(), "wizard", "config")
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	chartPath := path.Join(dir, policy.Chart)
	chart, err := loader.Load(chartPath)
	if err != nil {
		return fmt.Errorf("load traffic policy chart: %w", err)
	}
	image := "beclab/app-service@" + chart.Metadata.AppVersion
	if err = policy.WaitPrerequisites(ctx, k); err != nil {
		return err
	}
	rollout, err := policy.Prepare(ctx, k, image)
	if err != nil {
		return err
	}
	if err = rollout.BindFramework(dir); err != nil {
		return err
	}
	config, settings, err := utils.InitConfig(cfg, policy.Namespace)
	if err != nil {
		return err
	}
	if err = utils.UpgradeCharts(ctx, config, settings, policy.Chart, chartPath, "", policy.Namespace, rollout.Values(), false); err != nil {
		return err
	}
	if err := rollout.Wait(ctx, k); err != nil {
		return err
	}
	t.PipelineCache.Set(policy.Name, rollout)
	return nil
}

func CompleteSystemCharts(ctx context.Context, cfg *rest.Config, pipeline *cache.Cache) error {
	stored, _ := pipeline.Get(policy.Name)
	rollout, ok := stored.(*policy.Rollout)
	if !ok {
		return fmt.Errorf("missing traffic policy rollout")
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	return rollout.Complete(ctx, k)
}

// Use the same rollout for new installations and upgrades. Never infer a
// privileged cutover from a tag, an unrelated release or a stale Helm value.
func FrameworkTrafficValues(pipeline *cache.Cache, values map[string]any) (map[string]any, error) {
	stored, _ := pipeline.Get(policy.Name)
	rollout, ok := stored.(*policy.Rollout)
	if !ok || rollout == nil {
		return nil, fmt.Errorf("missing traffic policy rollout")
	}
	if values == nil {
		values = map[string]any{}
	}
	for key, value := range rollout.FrameworkValues() {
		values[key] = value
	}
	return values, nil
}
