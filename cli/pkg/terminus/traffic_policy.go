package terminus

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/utils"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
)

type InstallTrafficPolicyModule struct {
	common.KubeModule
}
type InstallTrafficPolicy struct {
	UpgradeOwner         string
	Tenants, Workloads   map[string]types.UID
	PreviousInstallation types.UID
	common.KubeAction
}

func (m *InstallTrafficPolicyModule) Init() {
	m.Name = "InstallTrafficPolicy"
	m.Tasks = []task.Interface{&task.LocalTask{Name: m.Name, Action: new(InstallTrafficPolicy)}}
}

func controllerImage(annotations map[string]string, version string) string {
	if image, ok := annotations["access.olares.io/controller-image"]; ok {
		return image
	}
	// Earlier wizards stored only a tag or digest in appVersion.
	switch {
	case version == "" || version == "unpublished":
		return ""
	case strings.HasPrefix(version, "sha256:"):
		return "beclab/app-service@" + version
	default:
		return "beclab/app-service:" + version
	}
}

func (t *InstallTrafficPolicy) Execute(runtime connector.Runtime) error {
	if enabled, err := HasTrafficRelease(t.PipelineCache, runtime.GetInstallerDir()); err != nil {
		return err
	} else if !enabled {
		return fmt.Errorf("missing traffic controller package")
	}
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
	chartPath := path.Join(dir, Chart)
	chart, err := loader.Load(chartPath)
	if err != nil {
		return fmt.Errorf("load traffic policy chart: %w", err)
	}
	image := controllerImage(chart.Metadata.Annotations, chart.Metadata.AppVersion)
	if err = WaitPrerequisites(ctx, k); err != nil {
		return err
	}
	rollout, err := Prepare(ctx, k, image)
	if err != nil {
		return err
	}
	owner := t.UpgradeOwner
	if owner == "" && t.KubeConf != nil && t.KubeConf.Arg != nil && t.KubeConf.Arg.User != nil {
		owner = t.KubeConf.Arg.User.UserName
	}
	if owner == "" {
		return fmt.Errorf("missing installer account")
	}
	d, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	installer, err := rollout.Configure(ctx, k, d, chart, owner, runtime.GetSystemInfo().GetLocalIp())
	if err != nil {
		return err
	}
	config, settings, err := utils.InitConfig(cfg, Namespace)
	if err != nil {
		return err
	}
	if t.UpgradeOwner != "" {
		if t.PreviousInstallation != "" && t.PreviousInstallation != rollout.uid || t.Tenants[rollout.userSpace] != rollout.owner {
			return fmt.Errorf("upgrade identity changed")
		}
		rollout.tenants, rollout.workloads, rollout.upgrade = t.Tenants, t.Workloads, true
	}
	if err = rollout.Scope(ctx, k); err != nil {
		return err
	}
	values := rollout.Values()
	values["helmInstaller"] = installer
	if err = utils.UpgradeCharts(ctx, config, settings, Chart, chartPath, "", Namespace, values, false); err != nil {
		return err
	}
	if err = rollout.Start(ctx, k, owner); err != nil {
		return err
	}
	t.PipelineCache.Set(Name, rollout)
	return nil
}

// RequireTrafficRollout keeps system charts behind the controller readiness gate.
func RequireTrafficRollout(pipeline *cache.Cache) (*Rollout, error) {
	stored, _ := pipeline.Get(Name)
	rollout, _ := stored.(*Rollout)
	if rollout == nil {
		return nil, fmt.Errorf("missing traffic policy rollout")
	}
	return rollout, nil
}

// Inspect a wizard once per pipeline. Never cache a partial extraction.
func HasTrafficRelease(pipeline *cache.Cache, dir string) (bool, error) {
	key := "traffic-release:" + dir
	if enabled, ok := pipeline.GetMustBool(key); ok {
		return enabled, nil
	}
	enabled, err := checkTrafficRelease(dir)
	if err == nil {
		pipeline.Set(key, enabled)
	}
	return enabled, err
}

func checkTrafficRelease(dir string) (bool, error) {
	root := filepath.Join(dir, "wizard/config")
	// The settings chart exists even in releases predating access control.
	// A missing installer directory must not look like a legacy release.
	settings, err := chartutil.LoadChartfile(filepath.Join(root, "settings/Chart.yaml"))
	if err != nil {
		return false, err
	}
	if settings.Name != "settings" {
		return false, fmt.Errorf("invalid settings chart")
	}
	_, declared := settings.Annotations["access.olares.io/traffic-controller"]
	// Older mesh packages predate the annotation. Still reject partial bundles.
	files := []string{
		"traffic-policy-controller/Chart.yaml", "traffic-policy-controller/templates/grants.yaml", "linkerd/Chart.yaml", "os-framework/templates/deploy/entry-channel.yaml",
		"settings/templates/crds/appcapabilitysets.access.olares.io.yaml",
		"settings/templates/crds/appaccessrequests.access.olares.io.yaml",
		"settings/templates/crds/appaccesspolicies.access.olares.io.yaml",
	}
	var found int
	for _, file := range files {
		info, err := os.Stat(filepath.Join(root, file))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return false, fmt.Errorf("invalid access template %s", file)
		}
		found++
	}
	if (declared || found != 0) && found != len(files) {
		return false, fmt.Errorf("incomplete access release")
	}
	if found == 0 {
		for _, name := range []string{Chart, "linkerd"} {
			if _, err := os.Stat(filepath.Join(root, name)); err == nil {
				return false, fmt.Errorf("incomplete access release")
			} else if !os.IsNotExist(err) {
				return false, err
			}
		}
	}
	return found != 0, nil
}

// UserCharts excludes stale proxy charts only when installing a traffic release.
func UserCharts(dir string, bundled bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list system charts: %w", err)
	}
	var charts []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") && (!bundled || entry.Name() != "systemserver") {
			charts = append(charts, entry.Name())
		}
	}
	return charts, nil
}

func (r *Rollout) Installation() (types.UID, string) { return r.uid, r.image }
