package terminus

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/manifest"
	policy "github.com/beclab/Olares/cli/pkg/trafficpolicy"
	"github.com/beclab/Olares/cli/pkg/utils"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
)

type InstallTrafficPolicyModule struct {
	common.KubeModule
	Manifest manifest.InstallationManifest
}
type InstallTrafficPolicy struct {
	common.KubeAction
	Manifest manifest.InstallationManifest
}

func (m *InstallTrafficPolicyModule) Init() {
	m.Name = "InstallTrafficPolicy"
	m.Tasks = []task.Interface{&task.LocalTask{Name: m.Name, Action: &InstallTrafficPolicy{Manifest: m.Manifest}}}
}

func (t *InstallTrafficPolicy) Execute(runtime connector.Runtime) error {
	dir := path.Join(runtime.GetInstallerDir(), "wizard", "config")
	// Fresh installs supply the manifest in the module. Upgrade stages
	// already loaded the target release into their shared pipeline cache.
	var err error
	items := t.Manifest
	if items == nil {
		items, err = manifest.FromCache(t.PipelineCache)
		if err != nil {
			return err
		}
	}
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
	cmd := "ctr -n k8s.io images list"
	if runtime.GetSystemInfo().IsDarwin() {
		binary, _ := t.PipelineCache.GetMustString(common.CacheCommandMinikubePath)
		if binary == "" {
			binary = common.CommandMinikube
		}
		profile := t.KubeConf.Arg.MinikubeProfile
		if !regexp.MustCompile(`^[a-zA-Z0-9_./-]+$`).MatchString(binary) || !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`).MatchString(profile) {
			return fmt.Errorf("invalid minikube configuration")
		}
		cmd = fmt.Sprintf("%s -p %s ssh --native-ssh=false 'sudo %s'", binary, profile, cmd)
	}
	images, err := runtime.GetRunner().SudoCmdContext(ctx, cmd, false, false)
	if err != nil {
		return err
	}
	image, err := policy.ResolveImage(items, images)
	if err != nil {
		return err
	}
	if err = policy.WaitPrerequisites(ctx, k); err != nil {
		return err
	}
	rollout, err := policy.Prepare(ctx, k, image)
	if err != nil {
		return err
	}
	if err = rollout.BindFramework(dir, items, images); err != nil {
		return err
	}
	config, settings, err := utils.InitConfig(cfg, policy.Namespace)
	if err != nil {
		return err
	}
	if err = utils.UpgradeCharts(ctx, config, settings, policy.Chart, path.Join(dir, policy.Chart), "", policy.Namespace, rollout.Values(), false); err != nil {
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
