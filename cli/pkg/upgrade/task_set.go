package upgrade

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/bootstrap/precheck"
	"github.com/beclab/Olares/cli/pkg/clientset"
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/container"
	containertemplates "github.com/beclab/Olares/cli/pkg/container/templates"
	"github.com/beclab/Olares/cli/pkg/core/action"
	cc "github.com/beclab/Olares/cli/pkg/core/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/logger"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/core/util"
	clistate "github.com/beclab/Olares/cli/pkg/daemon/state"
	"github.com/beclab/Olares/cli/pkg/gpu"
	"github.com/beclab/Olares/cli/pkg/gpu/amdgpu"
	"github.com/beclab/Olares/cli/pkg/gpu/intelgpu"
	"github.com/beclab/Olares/cli/pkg/images"
	"github.com/beclab/Olares/cli/pkg/k3s"
	k3stemplates "github.com/beclab/Olares/cli/pkg/k3s/templates"
	"github.com/beclab/Olares/cli/pkg/kubernetes"
	"github.com/beclab/Olares/cli/pkg/kubesphere"
	"github.com/beclab/Olares/cli/pkg/kubesphere/plugins"
	"github.com/beclab/Olares/cli/pkg/manifest"
	"github.com/beclab/Olares/cli/pkg/phase"
	"github.com/beclab/Olares/cli/pkg/plugins/network"
	"github.com/beclab/Olares/cli/pkg/plugins/network/templates"
	"github.com/beclab/Olares/cli/pkg/preinstall"
	"github.com/beclab/Olares/cli/pkg/storage"
	"github.com/beclab/Olares/cli/pkg/terminus"
	"github.com/beclab/Olares/cli/pkg/utils"
	"github.com/beclab/Olares/cli/version"
	appv1alpha1 "github.com/beclab/Olares/framework/app-service/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	srvconfig "github.com/containerd/containerd/services/server/config"
	"github.com/pelletier/go-toml"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kkubernetes "k8s.io/client-go/kubernetes"

	"github.com/pkg/errors"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	kruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

const cacheRebootNeeded = "reboot.needed"

// publishMarketPreinstallDeclaration declares what this version expects, and
// runs on every upgrade rather than on the one that introduced the mechanism.
// Each release has a declaration of its own, so a release that publishes none
// leaves Market with nothing to maintain after the upgrade.
//
// No installer directory is given: an upgrade brings no medium, so the
// declaration names the catalog apps of the version being upgraded to and
// nothing local. That version is this binary's, which is what performs the
// upgrade. Those catalog apps are the whole of what an upgrade declares, which
// is why it is the upgrade rather than the install that asks for them.
func publishMarketPreinstallDeclaration() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name: "PublishMarketPreinstallDeclaration",
			Action: &preinstall.PublishDeclarationAction{
				RootDir:       storage.OlaresRootDir,
				OSVersion:     version.VERSION,
				CatalogPolicy: preinstall.DeclareCatalogApps,
			},
		},
	}
}

type upgradeContainerdAction struct {
	common.KubeAction
}

func (u *upgradeContainerdAction) Execute(runtime connector.Runtime) error {
	m, err := manifest.FromCache(u.PipelineCache)
	if err != nil {
		return err
	}
	action := &container.SyncContainerd{
		ManifestAction: manifest.ManifestAction{
			Manifest: m,
			BaseDir:  runtime.GetBaseDir(),
		},
	}
	return action.Execute(runtime)
}

// upgradeContainerd replaces the container runtime binary on the machine and
// restarts it. Every node runs its own, and one at a time: restarting
// containerd takes that node's workloads down with it.
func upgradeContainerd() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "UpgradeContainerd",
			Action: new(upgradeContainerdAction),
		},
		&task.LocalTask{
			Name:   "RestartContainerd",
			Action: new(container.RestartContainerd),
		},
	}
}

// migrateContainerdConfigV3Action migrates an existing node's containerd config
// from the legacy v2 layout (inline registry.mirrors + inline nvidia runtime) to
// the v3 layout: a minimal config.toml with config_path=/etc/containerd/certs.d
// and imports=conf.d/*.toml, docker.io mirrors seeded into
// certs.d/docker.io/hosts.toml, and (on GPU nodes) the nvidia runtime moved to a
// conf.d/99-nvidia.toml drop-in. The v3 config has no per-node dynamic state, so
// it is safe to regenerate and overwrite: registry mirrors live in certs.d
// (reconciled by olaresd), and nvidia's runtime lives in its own drop-in.
type migrateContainerdConfigV3Action struct {
	common.KubeAction
}

func (a *migrateContainerdConfigV3Action) Execute(runtime connector.Runtime) error {
	// Read the node's currently-configured docker.io mirror(s) BEFORE overwriting
	// config.toml, so they can be carried over: prefer what is actually on the node
	// (an already-migrated certs.d, or the legacy v2 inline registry.mirrors), and
	// fall back to the CLI-configured default only when the node has none.
	mirrors := existingDockerMirrors()
	if len(mirrors) == 0 {
		mirrors = containertemplates.MirrorList(a.KubeConf)
	} else {
		logger.Infof("preserving existing docker.io mirror(s) across containerd v3 migration: %v", mirrors)
	}

	configData := util.Data{
		"SandBoxImage": images.GetImage(runtime, a.KubeConf, "pause").ImageName(),
		"DataRoot":     containertemplates.DataRoot(a.KubeConf),
		"FsType":       a.KubeConf.Arg.SystemInfo.GetFsType(),
		"ZfsRootPath":  cc.ZfsSnapshotter,
	}
	if err := (&action.Template{
		Name:     "MigrateContainerdConfig",
		Template: containertemplates.ContainerdConfig,
		Dst:      "/etc/containerd/config.toml",
		Data:     configData,
	}).Execute(runtime); err != nil {
		return errors.Wrap(errors.WithStack(err), "regenerate containerd v3 config failed")
	}
	if err := (&action.Template{
		Name:     "MigrateContainerdRegistryHosts",
		Template: containertemplates.ContainerdRegistryHosts,
		Dst:      "/etc/containerd/certs.d/docker.io/hosts.toml",
		Data:     util.Data{"Mirrors": mirrors},
	}).Execute(runtime); err != nil {
		return errors.Wrap(errors.WithStack(err), "seed containerd docker.io hosts.toml failed")
	}

	// On GPU nodes the old inline nvidia runtime was just overwritten; re-apply it
	// as a conf.d drop-in via the (drop-in aware) nvidia-container-toolkit.
	return a.migrateNvidiaContainerRuntime(runtime)
}

func (a *migrateContainerdConfigV3Action) migrateNvidiaContainerRuntime(runtime connector.Runtime) error {
	return (&migrateNvidiaContainerToolkitAction{KubeAction: a.KubeAction}).Execute(runtime)
}

type migrateNvidiaContainerToolkitAction struct {
	common.KubeAction
}

func (a *migrateNvidiaContainerToolkitAction) Execute(runtime connector.Runtime) error {
	model, _, err := utils.DetectNvidiaModelAndArch(runtime)
	if err != nil {
		// A detection error means the probe command itself could not run (infra /
		// sudo failure); "no GPU" instead returns an empty model with no error.
		// Since the v2->v3 rewrite just removed any inline nvidia runtime, silently
		// skipping on error would leave a GPU node without a default runtime, so
		// fail loudly and let the upgrade be retried.
		return errors.Wrap(errors.WithStack(err), "detect nvidia gpu for toolkit migration failed")
	}
	if strings.TrimSpace(model) == "" {
		return nil
	}
	logger.Infof("nvidia gpu detected (%s), migrating nvidia container runtime to a conf.d drop-in", model)
	if err := (&gpu.InstallNvidiaContainerToolkit{KubeAction: a.KubeAction}).Execute(runtime); err != nil {
		return errors.Wrap(errors.WithStack(err), "install nvidia-container-toolkit failed")
	}
	if err := (&gpu.ConfigureContainerdRuntime{}).Execute(runtime); err != nil {
		return errors.Wrap(errors.WithStack(err), "configure nvidia containerd runtime failed")
	}
	return nil
}

func migrateNvidiaContainerToolkit() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "MigrateNvidiaContainerToolkit",
			Action: new(migrateNvidiaContainerToolkitAction),
			Retry:  3,
			Delay:  10 * time.Second,
		},
		&task.LocalTask{
			Name:    "RestartNvidiaContainerd",
			Prepare: new(gpu.NvidiaGraphicsCard),
			Action:  new(container.RestartContainerd),
			Retry:   3,
			Delay:   10 * time.Second,
		},
	}
}

const (
	legacyContainerdConfigPath = "/etc/containerd/config.toml"
	dockerCertsDHostsPath      = "/etc/containerd/certs.d/docker.io/hosts.toml"
)

// existingDockerMirrors returns the docker.io mirror endpoints currently
// configured on this node so a v2->v3 migration can carry them over. It prefers
// an already-migrated certs.d hosts.toml, then falls back to the legacy config v2
// inline registry.mirrors."docker.io" (excluding the canonical docker.io upstream,
// which becomes the hosts.toml `server` rather than a mirror host).
func existingDockerMirrors() []string {
	return existingDockerMirrorsFrom(dockerCertsDHostsPath, legacyContainerdConfigPath)
}

func existingDockerMirrorsFrom(certsDHostsPath, legacyConfigPath string) []string {
	// already migrated (v3): preserve whatever mirror hosts certs.d already has.
	if data, err := os.ReadFile(certsDHostsPath); err == nil {
		if hosts := parseHostsTOMLMirrors(data); len(hosts) > 0 {
			return hosts
		}
	}

	// legacy v2: read inline registry.mirrors."docker.io".endpoint.
	if _, err := os.Stat(legacyConfigPath); err != nil {
		return nil
	}
	cfg := &srvconfig.Config{}
	if err := srvconfig.LoadConfig(legacyConfigPath, cfg); err != nil {
		logger.Warnf("read existing containerd config for mirror preservation failed: %v", err)
		return nil
	}
	plugins, ok := cfg.Plugins["io.containerd.grpc.v1.cri"]
	if !ok {
		return nil
	}
	raw := plugins.GetPath([]string{"registry", "mirrors", "docker.io", "endpoint"})
	eps, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	var mirrors []string
	for _, e := range eps {
		s, ok := e.(string)
		if !ok {
			continue
		}
		if s = strings.TrimSpace(s); s == "" || isDockerCanonicalEndpoint(s) {
			continue
		}
		mirrors = append(mirrors, s)
	}
	return mirrors
}

// isDockerCanonicalEndpoint reports whether ep is a canonical docker.io upstream
// (the fallback, not a mirror) that should not be carried over as a mirror host.
func isDockerCanonicalEndpoint(ep string) bool {
	u, err := url.Parse(ep)
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "registry-1.docker.io", "index.docker.io", "docker.io":
		return true
	}
	return false
}

// parseHostsTOMLMirrors returns the [host."<url>"] mirror endpoints from a
// containerd certs.d hosts.toml, ordered by their position in the file (highest
// priority first). TOML tables are unordered as a data model, so — like
// containerd's own resolver — we recover precedence from each host table's source
// line number rather than map iteration order.
func parseHostsTOMLMirrors(data []byte) []string {
	tree, err := toml.LoadBytes(data)
	if err != nil {
		return nil
	}
	hostTree, ok := tree.Get("host").(*toml.Tree)
	if !ok {
		return nil
	}
	hosts := hostTree.Keys()
	// Note: use GetPath (single path element), not Get — Get treats the key as a
	// dot-separated path, which would mangle host URLs that contain dots/colons.
	sort.SliceStable(hosts, func(i, j int) bool {
		ti, _ := hostTree.GetPath([]string{hosts[i]}).(*toml.Tree)
		tj, _ := hostTree.GetPath([]string{hosts[j]}).(*toml.Tree)
		if ti == nil || tj == nil {
			return false
		}
		return ti.Position().Line < tj.Position().Line
	})
	return hosts
}

// migrateContainerdConfigV3 regenerates the v3 containerd config (+ nvidia
// drop-in on GPU nodes) and restarts containerd to load it.
//
// The config lives in /etc/containerd on each machine and the nvidia drop-in
// depends on which GPU that machine has, so every node migrates its own — and
// one at a time, because the restart interrupts everything running there.
func migrateContainerdConfigV3() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "MigrateContainerdConfigV3",
			Action: new(migrateContainerdConfigV3Action),
			Retry:  3,
			Delay:  10 * time.Second,
		},
		&task.LocalTask{
			Name:   "RestartContainerd",
			Action: new(container.RestartContainerd),
		},
	}
}

func upgradeKSCore() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "CopyEmbeddedKSManifests",
			Action: new(plugins.CopyEmbedFiles),
		},
		&task.LocalTask{
			Name:   "UpgradeKSCore",
			Action: new(plugins.CreateKsCore),
			Retry:  10,
			Delay:  10 * time.Second,
		},
		&task.LocalTask{
			Name:   "CheckKSCoreRunning",
			Action: new(kubesphere.Check),
			Retry:  20,
			Delay:  10 * time.Second,
		},
	}
}

func upgradePrometheusServiceMonitorKubelet() []task.Interface {
	return []task.Interface{
		// prometheus kubelet ServiceMonitor
		&task.LocalTask{
			Name:   "ApplyKubeletServiceMonitor",
			Action: new(applyKubeletServiceMonitorAction),
			Retry:  5,
			Delay:  5 * time.Second,
		},
	}
}

func upgradeKsConfig() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "CopyEmbeddedKSManifests",
			Action: new(plugins.CopyEmbedFiles),
		},
		&task.LocalTask{
			Name:   "ApplyKsConfigManifests",
			Action: new(plugins.ApplyKsConfigManifests),
			Retry:  5,
			Delay:  5 * time.Second,
		},
	}
}

// applyKubeletServiceMonitorAction applies embedded prometheus kubelet ServiceMonitor
type applyKubeletServiceMonitorAction struct {
	common.KubeAction
}

func (a *applyKubeletServiceMonitorAction) Execute(runtime connector.Runtime) error {
	kubectlpath, err := util.GetCommand(common.CommandKubectl)
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "kubectl not found")
	}
	manifest := path.Join(runtime.GetInstallerDir(), cc.BuildFilesCacheDir, cc.BuildDir, "prometheus", "kubernetes", "kubernetes-serviceMonitorKubelet.yaml")
	if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("%s apply -f %s", kubectlpath, manifest), false, true); err != nil {
		return errors.Wrap(errors.WithStack(err), "apply kubelet ServiceMonitor failed")
	}
	return nil
}

// applyNodeExporterAction applies embedded node-exporter
type applyNodeExporterAction struct {
	common.KubeAction
}

func (a *applyNodeExporterAction) Execute(runtime connector.Runtime) error {
	kubectlpath, err := util.GetCommand(common.CommandKubectl)
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "kubectl not found")
	}
	manifest := path.Join(runtime.GetInstallerDir(), cc.BuildFilesCacheDir, cc.BuildDir, "prometheus", "node-exporter", "node-exporter-daemonset.yaml")
	if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("%s apply -f %s", kubectlpath, manifest), false, true); err != nil {
		return errors.Wrap(errors.WithStack(err), "apply node-exporter failed")
	}
	return nil
}

func upgradeNodeExporter() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "CopyEmbeddedKSManifests",
			Action: new(plugins.CopyEmbedFiles),
		},
		&task.LocalTask{
			Name:   "applyNodeExporterManifests",
			Action: new(applyNodeExporterAction),
		},
	}
}

// The kube files are regenerated by two different sets of tasks with two
// different scopes, and the split is not cosmetic.
//
// On k3s each machine has its own k3s.service carrying its own kubelet flags,
// so regenerating is something every node does to itself. On kubeadm the same
// job is done by re-running kubeadm init against the control plane's config,
// which writes control-plane manifests and certificates: on a worker that is
// not a regeneration, it is a promotion. Running one function on every node
// would do the right thing for one distribution and rebuild the cluster for
// the other.
//
// Both end in the same wait. Whatever restarts the apiserver has to see it
// answer again before anything downstream assumes it can talk to it, and
// keeping the wait inside these functions is what makes them safe to place in
// whichever stage suits their scope.
func apiServerBackUp() task.Interface {
	return &task.LocalTask{
		Name:   "WaitForKubeAPIServerUp",
		Action: new(precheck.GetKubernetesNodesStatus),
		Retry:  10,
		Delay:  10,
	}
}

// regenerateKubeFilesOnNode is the half every machine does to itself. It is
// empty on kubeadm, where nothing about this is a node's own business.
func regenerateKubeFilesOnNode() []task.Interface {
	if phase.GetKubeType() != common.K3s {
		return nil
	}
	return []task.Interface{
		&task.LocalTask{
			Name:   "RegenerateK3sService",
			Action: new(k3s.GenerateK3sService),
		},
		&task.LocalTask{
			Name: "RestartK3sService",
			Action: &terminus.SystemctlCommand{
				Command:             "restart",
				UnitNames:           []string{k3stemplates.K3sService.Name()},
				DaemonReloadPreExec: true,
			},
		},
		apiServerBackUp(),
	}
}

// regenerateKubeFilesOnControlNode is the kubeadm half, and only the control
// node may run it. Empty on k3s.
//
// A kubeadm cluster's compute nodes therefore keep the reserve they were
// joined with, which is what they did before any of this was split up. Giving
// them the new one needs a way to rewrite a worker's kubelet config that does
// not go through kubeadm init, and inventing one here — untested, on the
// distribution neither the test rig nor the default install uses — would risk
// far more than the reserve is worth.
func regenerateKubeFilesOnControlNode() []task.Interface {
	if phase.GetKubeType() == common.K3s {
		return nil
	}
	return []task.Interface{
		&task.LocalTask{
			Name: "RegenerateKubeadmConfig",
			Action: &kubernetes.GenerateKubeadmConfig{
				IsInitConfiguration: true,
			},
		},
		&task.LocalTask{
			Name:   "RegenerateK8sFilesWithKubeadm",
			Action: new(terminus.RegenerateFilesForK8s),
		},
		apiServerBackUp(),
	}
}

type upgradeL4BFLProxy struct {
	common.KubeAction
	Tag             string
	UseBundledImage bool
}

func (u *upgradeL4BFLProxy) Execute(runtime connector.Runtime) error {
	kube, err := kubeClientFromRuntime()
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to create kubernetes client")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	exists, err := l4ProxyDeploymentExists(ctx, kube)
	if err != nil {
		return err
	}
	if !exists {
		logger.Infof("%s deployment not found in namespace %s, skipping L4 upgrade to version %s",
			l4ProxyDeploymentName, l4ProxyNamespace, u.Tag)
		return nil
	}

	image := "beclab/l4-bfl-proxy:" + u.Tag
	if u.UseBundledImage {
		image, err = bundledL4ProxyImage(runtime.GetInstallerDir())
		if err != nil {
			return err
		}
		if image == "" {
			logger.Infof("legacy installer has no L4 image declaration; preserving the running image")
			return nil
		}
	}
	deployments := kube.AppsV1().Deployments(l4ProxyNamespace)
	return updateL4ProxyImage(ctx, deployments, image)
}

type l4ProxyDeployments interface {
	Get(context.Context, string, metav1.GetOptions) (*appsv1.Deployment, error)
	Patch(context.Context, string, types.PatchType, []byte, metav1.PatchOptions, ...string) (*appsv1.Deployment, error)
}

func updateL4ProxyImage(ctx context.Context, deployments l4ProxyDeployments, image string) error {
	current, err := deployments.Get(ctx, l4ProxyDeploymentName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	for index, container := range current.Spec.Template.Spec.Containers {
		if container.Name != "proxy" {
			continue
		}
		if container.Image == image {
			return nil
		}
		imagePath := fmt.Sprintf("/spec/template/spec/containers/%d/image", index)
		patch, err := json.Marshal([]map[string]any{
			{"op": "test", "path": "/metadata/resourceVersion", "value": current.ResourceVersion},
			{"op": "replace", "path": imagePath, "value": image},
		})
		if err != nil {
			return err
		}
		if _, err := deployments.Patch(ctx, l4ProxyDeploymentName, types.JSONPatchType, patch, metav1.PatchOptions{}); err != nil {
			return fmt.Errorf("update L4 proxy image: %w", err)
		}
		logger.Infof("L4 rollout requested for image %s", image)
		return nil
	}
	return fmt.Errorf("L4 deployment has no proxy container")
}

var l4ReleaseImagePattern = regexp.MustCompile("^beclab/l4-bfl-proxy(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}|@sha256:[0-9a-f]{64})$")

func bundledL4ProxyImage(installerDir string) (string, error) {
	file := filepath.Join(installerDir, "wizard", "config", "launcher", "l4-proxy-release.yaml")
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var manifest struct {
		Output struct {
			Containers []struct{ Name string }
		}
	}
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf("read bundled L4 release manifest: %w", err)
	}
	if len(manifest.Output.Containers) != 1 {
		return "", fmt.Errorf("bundled L4 release manifest must declare exactly one image")
	}
	image := manifest.Output.Containers[0].Name
	if !l4ReleaseImagePattern.MatchString(image) || strings.HasSuffix(image, ":latest") {
		return "", fmt.Errorf("invalid bundled L4 image reference")
	}
	return image, nil
}

func l4ProxyDeploymentExists(ctx context.Context, kube kkubernetes.Interface) (bool, error) {
	_, err := kube.AppsV1().Deployments(l4ProxyNamespace).Get(ctx, l4ProxyDeploymentName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, errors.Wrapf(errors.WithStack(err), "failed to get deployment %s/%s",
			l4ProxyNamespace, l4ProxyDeploymentName)
	}
	return true, nil
}

type upgradeGPUDriverIfNeeded struct {
	common.KubeAction
}

// fixProcModprobePath fixes the /proc/sys/kernel/modprobe path issue that can cause
// nvidia-installer to fail with error:
// "The path to the `modprobe` utility reported by '/proc/sys/kernel/modprobe', ”, differs from
// the path determined by `nvidia-installer`, `/bin/kmod`, and does not appear to point to a
// valid `modprobe` binary."
//
// This function checks if /proc/sys/kernel/modprobe is empty or invalid, and if so,
// writes a valid modprobe path to it.
func fixProcModprobePath() {
	const procModprobePath = "/proc/sys/kernel/modprobe"

	modprobePaths := []string{
		"/sbin/modprobe",
		"/usr/sbin/modprobe",
		"/bin/modprobe",
		"/usr/bin/modprobe",
	}

	data, err := os.ReadFile(procModprobePath)
	if err != nil {
		logger.Warnf("failed to read %s: %v", procModprobePath, err)
	}
	currentPath := strings.TrimSpace(string(data))

	// Check if current path is valid (non-empty and executable)
	if currentPath != "" {
		if util.IsExecutable(currentPath) {
			logger.Debugf("%s already contains valid path: %s", procModprobePath, currentPath)
			return
		}
		// in case it's a symlink that resolves to a valid executable
		if resolved, err := filepath.EvalSymlinks(currentPath); err == nil && resolved != "" {
			if util.IsExecutable(resolved) {
				logger.Debugf("%s contains symlink %s -> %s which is valid", procModprobePath, currentPath, resolved)
				return
			}
		}
		logger.Warnf("%s contains invalid path: '%s', attempting to fix", procModprobePath, currentPath)
	} else {
		logger.Warnf("%s is empty, attempting to fix", procModprobePath)
	}

	if lookPath, err := exec.LookPath("modprobe"); err == nil && lookPath != "" {
		modprobePaths = append([]string{lookPath}, modprobePaths...)
	}

	for _, modprobePath := range modprobePaths {
		if !util.IsExecutable(modprobePath) {
			continue
		}

		if err := os.WriteFile(procModprobePath, []byte(modprobePath), 0644); err != nil {
			logger.Warnf("failed to write %s to %s: %v", modprobePath, procModprobePath, err)
			continue
		}

		logger.Infof("successfully fixed %s: set to %s", procModprobePath, modprobePath)
		return
	}

	// If we get here, we couldn't fix it, but we log a warning and continue
	// The nvidia-installer might still work, or it might fail, but we don't want to block the upgrade
	logger.Warnf("could not fix %s, nvidia-installer may fail; continuing anyway", procModprobePath)
}

func (a *upgradeGPUDriverIfNeeded) Execute(runtime connector.Runtime) error {
	sys := runtime.GetSystemInfo()
	if sys.IsWsl() {
		return nil
	}
	if !(sys.IsUbuntu() || sys.IsDebian()) {
		return nil
	}
	// NVIDIA DGX Spark / GB10 OEM systems ship and manage their own GPU driver
	// stack as part of the OS. The driver is intertwined with vendor packages
	// and an nvidia-branded kernel, so reusing the generic uninstall/runfile
	// upgrade flow here is unsafe (it can purge unrelated system packages and
	// break the machine). Skip the driver upgrade entirely on these systems.
	if sys.IsGB10Chip() {
		logger.Info("detected NVIDIA DGX Spark / GB10 system, skipping GPU driver upgrade")
		return nil
	}

	model, _, err := utils.DetectNvidiaModelAndArch(runtime)
	if err != nil {
		return err
	}
	if strings.TrimSpace(model) == "" {
		return nil
	}

	m, err := manifest.FromCache(a.PipelineCache)
	if err != nil {
		return err
	}
	item, err := m.Get("cuda-driver")
	if err != nil {
		return err
	}
	var targetDriverVersionStr string
	if parts := strings.Split(item.Filename, "-"); len(parts) >= 3 {
		targetDriverVersionStr = strings.TrimSuffix(parts[len(parts)-1], ".run")
	}
	if targetDriverVersionStr == "" {
		return fmt.Errorf("failed to parse target CUDA driver version from %s", item.Filename)
	}
	targetVersion, err := semver.NewVersion(targetDriverVersionStr)
	if err != nil {
		return fmt.Errorf("invalid target driver version '%s': %v", targetDriverVersionStr, err)
	}

	var needUpgrade bool

	status, derr := utils.GetNvidiaStatus(runtime)
	// for now, consider it as not installed if error occurs
	// and continue to upgrade
	if derr != nil {
		logger.Warnf("failed to detect NVIDIA driver status, assuming upgrade is needed: %v", derr)
		needUpgrade = true
	}

	if status != nil && status.Installed {
		currentStr := status.DriverVersion
		if status.Mismatch && status.LibraryVersion != "" {
			currentStr = status.LibraryVersion
		}
		if v, perr := semver.NewVersion(currentStr); perr == nil {
			needUpgrade = targetVersion.GreaterThan(v)
		} else {
			// cannot parse current version, assume upgrade needed
			needUpgrade = true
		}
	} else {
		needUpgrade = true
	}

	changed := false
	if needUpgrade {
		// if apt-installed, uninstall apt nvidia packages but keep toolkit
		if status != nil && status.InstallMethod != utils.GPUDriverInstallMethodRunfile {
			if err := new(gpu.UninstallNvidiaDrivers).Execute(runtime); err != nil {
				return err
			}
		}
		_, _ = runtime.GetRunner().SudoCmd("apt-get update", false, true)
		if _, err := runtime.GetRunner().SudoCmd("DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends dkms build-essential linux-headers-$(uname -r)", false, true); err != nil {
			return errors.Wrap(errors.WithStack(err), "failed to install kernel build dependencies for NVIDIA runfile")
		}

		fixProcModprobePath()

		// install runfile
		runfile := item.FilePath(runtime.GetBaseDir())
		if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("chmod +x %s", runfile), false, true); err != nil {
			return errors.Wrap(errors.WithStack(err), "failed to chmod +x runfile")
		}
		cmd := fmt.Sprintf("sh %s -z --no-x-check --allow-installation-with-running-driver --no-check-for-alternate-installs --dkms --rebuild-initramfs -s", runfile)
		if _, err := runtime.GetRunner().SudoCmd(cmd, false, true); err != nil {
			return errors.Wrap(errors.WithStack(err), "failed to install NVIDIA driver via runfile")
		}
		client, err := clientset.NewKubeClient()
		if err != nil {
			return errors.Wrap(errors.WithStack(err), "kubeclient create error")
		}
		err = gpu.SetNodeGpuModeLabel(context.Background(), client.CtrlRuntime(), gpu.NvidiaCardType, &targetDriverVersionStr, ptr.To(common.CurrentVerifiedCudaVersion), ptr.To("true"))
		if err != nil {
			return err
		}
		changed = true
	}

	needReboot := changed || (status != nil && status.Mismatch)
	a.PipelineCache.Set(cacheRebootNeeded, needReboot)
	if needReboot {
		// Drop a tmpfs marker now, before the OlaresVersion CR is flipped in
		// the next task. It lives under /run and is cleared automatically
		// once the machine reboots.
		//
		// Failing to write it fails this task, because on a cluster the
		// marker is the only thing that remembers a reboot is owed. The two
		// tasks no longer share a process — the driver is installed in one
		// stage and RebootIfNeeded runs in a later one — so the pipeline
		// cache that used to carry the answer is empty by then, and the
		// orchestrator reads the same marker to decide whether to wait for
		// this machine to go down. Without it the node keeps the new driver,
		// never restarts into it, and nothing anywhere says so. That is worth
		// stopping for; it was only ever a warning when the marker did no
		// more than keep olaresd reporting "rebooting" for a few seconds.
		if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("touch %s", clistate.UpgradeRebootMarkFile), false, false); err != nil {
			return errors.Wrapf(errors.WithStack(err),
				"failed to record that this machine owes a reboot (%s)", clistate.UpgradeRebootMarkFile)
		}
	}
	return nil
}

type rebootIfNeeded struct {
	common.KubeAction
}

// Execute reboots the machine if the driver upgrade decided one was needed.
//
// The two tasks do not necessarily share a process. On a cluster they are
// separate stages, run by separate olares-cli invocations, and the pipeline
// cache does not survive between them — so the marker file the driver upgrade
// already writes is the answer that does. The cache is still consulted first:
// on a single node the two do share a process, and reading what the previous
// task set is exactly the behavior this task has always had.
func (r *rebootIfNeeded) Execute(runtime connector.Runtime) error {
	needed, ok := r.PipelineCache.GetMustBool(cacheRebootNeeded)
	if !ok {
		if _, err := os.Stat(clistate.UpgradeRebootMarkFile); err == nil {
			needed = true
		} else if !os.IsNotExist(err) {
			return errors.Wrapf(errors.WithStack(err),
				"failed to read the upgrade reboot marker %s", clistate.UpgradeRebootMarkFile)
		}
	}
	if needed {
		_, _ = runtime.GetRunner().SudoCmd("reboot now", false, false)
	}
	return nil
}

// upgradeGPUDriver installs the target NVIDIA driver on the machine it runs
// on. Every node has its own GPU and its own kernel to build against, and the
// runfile installer is heavy enough that two nodes should not do it at once.
func upgradeGPUDriver() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "UpgradeGPUDriver",
			Action: new(upgradeGPUDriverIfNeeded),
		},
	}
}

// rebootAfterGPUDriver restarts the nodes whose driver changed, compute nodes
// first and the control node last, one at a time. It is the last thing an
// upgrade does on a machine.
func rebootAfterGPUDriver() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "RebootIfNeeded",
			Action: new(rebootIfNeeded),
		},
	}
}

// applyNodeExporterServiceMonitorAction applies embedded prometheus node-exporter ServiceMonitor
type applyNodeExporterServiceMonitorAction struct {
	common.KubeAction
}

func (a *applyNodeExporterServiceMonitorAction) Execute(runtime connector.Runtime) error {
	kubectlpath, err := util.GetCommand(common.CommandKubectl)
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "kubectl not found")
	}
	manifest := path.Join(runtime.GetInstallerDir(), cc.BuildFilesCacheDir, cc.BuildDir, "prometheus", "node-exporter", "node-exporter-serviceMonitor.yaml")
	if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("%s apply -f %s", kubectlpath, manifest), false, true); err != nil {
		return errors.Wrap(errors.WithStack(err), "apply node-exporter ServiceMonitor failed")
	}
	return nil
}

// applyKubernetesPrometheusRuleAction applies embedded prometheus kubernetes prometheusRule
type applyKubernetesPrometheusRuleAction struct {
	common.KubeAction
}

func (a *applyKubernetesPrometheusRuleAction) Execute(runtime connector.Runtime) error {
	kubectlpath, err := util.GetCommand(common.CommandKubectl)
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "kubectl not found")
	}
	manifest := path.Join(runtime.GetInstallerDir(), cc.BuildFilesCacheDir, cc.BuildDir, "prometheus", "kubernetes", "kubernetes-prometheusRule.yaml")
	if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("%s apply -f %s", kubectlpath, manifest), false, true); err != nil {
		return errors.Wrap(errors.WithStack(err), "apply kubernetes prometheusRule failed")
	}
	return nil
}

// applyKubernetesPrometheusOperatorAction applies embedded prometheus kubernetes prometheus operator
type applyKubernetesPrometheusOperatorAction struct {
	common.KubeAction
}

func (a *applyKubernetesPrometheusOperatorAction) Execute(runtime connector.Runtime) error {
	kubectlpath, err := util.GetCommand(common.CommandKubectl)
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "kubectl not found")
	}
	manifest := path.Join(runtime.GetInstallerDir(), cc.BuildFilesCacheDir, cc.BuildDir, "prometheus", "prometheus-operator", "prometheus-operator-deployment.yaml")
	if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("%s apply -f %s --force-conflicts --server-side", kubectlpath, manifest), false, true); err != nil {
		return errors.Wrap(errors.WithStack(err), "apply prometheus-operator failed")
	}
	return nil
}

func upgradeNodeExporterServiceMonitor() []task.Interface {
	return []task.Interface{
		// prometheus node-exporter ServiceMonitor
		&task.LocalTask{
			Name:   "ApplyNodeExporterServiceMonitor",
			Action: new(applyNodeExporterServiceMonitorAction),
			Retry:  5,
			Delay:  5 * time.Second,
		},
	}
}

func upgradeKubernetesPrometheusRule() []task.Interface {
	return []task.Interface{
		// prometheus kubernetes prometheusRule
		&task.LocalTask{
			Name:   "ApplyKubernetesPrometheusRule",
			Action: new(applyKubernetesPrometheusRuleAction),
			Retry:  5,
			Delay:  5 * time.Second,
		},
	}
}

// applyPrometheusAction applies embedded prometheus Prometheus manifest
type applyPrometheusAction struct {
	common.KubeAction
}

func (a *applyPrometheusAction) Execute(runtime connector.Runtime) error {
	kubectlpath, err := util.GetCommand(common.CommandKubectl)
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "kubectl not found")
	}
	manifest := path.Join(runtime.GetInstallerDir(), cc.BuildFilesCacheDir, cc.BuildDir, "prometheus", "prometheus", "prometheus-prometheus.yaml")
	if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("%s apply -f %s", kubectlpath, manifest), false, true); err != nil {
		return errors.Wrap(errors.WithStack(err), "apply prometheus failed")
	}
	return nil
}

func upgradePrometheus() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "CopyEmbeddedKSManifests",
			Action: new(plugins.CopyEmbedFiles),
		},
		&task.LocalTask{
			Name:   "ApplyPrometheus",
			Action: new(applyPrometheusAction),
			Retry:  5,
			Delay:  5 * time.Second,
		},
	}
}

// upgradeIntelGPUPlugin reuses the install-time Intel GPU stack tasks
// (labels, optional dGPU drivers, NFD, device plugin, xpumd). Individual
// tasks are gated by HasAnyIntelGPU / HasQualifyingIntelDGPU so non-Intel
// nodes skip them during upgrade.
func upgradeIntelGPUPlugin() []task.Interface {
	return intelGPUClusterTasks()
}

// upgradeAmdDeviceMetricsExporter installs/upgrades only the AMD
// device-metrics-exporter chart. Unlike the Intel stack, the AMD device plugin
// and ROCm are not touched on upgrade. The tasks are gated by HasAmdDiscreteGPU
// so nodes without a discrete AMD GPU skip them.
func upgradeAmdDeviceMetricsExporter() []task.Interface {
	return []task.Interface{
		&task.LocalTask{Name: "InstallDeviceMetricsExporter",
			Prepare: &clusterHasGPU{modes: []string{gpu.AmdGpuType}},
			Action:  new(amdgpu.InstallDeviceMetricsExporter), Retry: 3, Delay: 5 * time.Second},
	}
}

func upgradePrometheusOperator() []task.Interface {
	return []task.Interface{
		// prometheus operator
		&task.LocalTask{
			Name:   "ApplyKubernetesPrometheusOperatorAction",
			Action: new(applyKubernetesPrometheusOperatorAction),
			Retry:  5,
			Delay:  5 * time.Second,
		},
	}
}

type waitForStatefulSetReady struct {
	common.KubeAction
	Namespace string
	Name      string
	InitDelay time.Duration
}

func (w *waitForStatefulSetReady) Execute(_ connector.Runtime) error {
	if w.InitDelay > 0 {
		logger.Infof("waiting %s before checking statefulset %s/%s", w.InitDelay, w.Namespace, w.Name)
		time.Sleep(w.InitDelay)
	}

	config, err := ctrl.GetConfig()
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to get kubernetes config")
	}

	scheme := kruntime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to add apps/v1 scheme")
	}

	c, err := ctrlclient.New(config, ctrlclient.Options{Scheme: scheme})
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to create client")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var sts appsv1.StatefulSet
	key := ctrlclient.ObjectKey{Namespace: w.Namespace, Name: w.Name}
	if err := c.Get(ctx, key, &sts); err != nil {
		return errors.Wrapf(errors.WithStack(err), "failed to get statefulset %s/%s", w.Namespace, w.Name)
	}

	if sts.Status.ObservedGeneration < sts.Generation {
		return fmt.Errorf("statefulset %s/%s rollout not observed yet (generation %d, observed %d)",
			w.Namespace, w.Name, sts.Generation, sts.Status.ObservedGeneration)
	}

	replicas := int32(1)
	if sts.Spec.Replicas != nil {
		replicas = *sts.Spec.Replicas
	}

	if sts.Status.UpdatedReplicas < replicas {
		return fmt.Errorf("statefulset %s/%s not fully updated: %d/%d updated",
			w.Namespace, w.Name, sts.Status.UpdatedReplicas, replicas)
	}

	if sts.Status.ReadyReplicas < replicas {
		return fmt.Errorf("statefulset %s/%s not ready: %d/%d ready",
			w.Namespace, w.Name, sts.Status.ReadyReplicas, replicas)
	}

	if sts.Status.CurrentRevision != sts.Status.UpdateRevision {
		return fmt.Errorf("statefulset %s/%s revision mismatch: current=%s update=%s",
			w.Namespace, w.Name, sts.Status.CurrentRevision, sts.Status.UpdateRevision)
	}

	logger.Infof("statefulset %s/%s is ready", w.Namespace, w.Name)
	return nil
}

// newComputeFormatManifestVersion is the OlaresManifest (CfgFileVersion)
// version from which apps declare their compute needs through the per-mode
// resource matrix (spec.resources / accelerator) instead of the scalar
// spec.requiredGpu. From this version on, SelectedGpuType is chosen
// authoritatively by the install-time auto-selector.
var newComputeFormatManifestVersion = semver.MustParse("0.12.0")

// isNewComputeFormatManifest reports whether cfgFileVersion is a new-format
// (>= 0.12.0) manifest. An empty or unparseable version is treated as legacy
// (older manifests predate reliable CfgFileVersion stamping), so the legacy
// backfill heuristics still apply to them.
func isNewComputeFormatManifest(cfgFileVersion string) bool {
	v, err := semver.NewVersion(strings.TrimSpace(cfgFileVersion))
	if err != nil {
		return false
	}
	return v.Compare(newComputeFormatManifestVersion) >= 0
}

type backfillAppGPUConfig struct {
	common.KubeAction
}

func (a *backfillAppGPUConfig) Execute(_ connector.Runtime) error {
	config, err := ctrl.GetConfig()
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to get kubernetes config")
	}

	scheme := kruntime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to add app-service scheme")
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to add apps/v1 scheme")
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to add corev1 scheme")
	}

	c, err := ctrlclient.New(config, ctrlclient.Options{Scheme: scheme})
	if err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to create controller-runtime client")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var amList appv1alpha1.ApplicationManagerList
	if err := c.List(ctx, &amList); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to list applicationmanagers")
	}
	var gpuType = "nvidia"
	var nodeList corev1.NodeList
	if err := c.List(ctx, &nodeList); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to list nodes")
	}
	for _, node := range nodeList.Items {
		annoGpuType := node.Annotations["gpu.bytetrade.io/type"]
		if annoGpuType != "" {
			gpuType = annoGpuType
			break
		}
	}

	patchedCount := 0
	for i := range amList.Items {
		am := &amList.Items[i]
		if am.Spec.Config == "" {
			continue
		}

		var appCfg appcfg.ApplicationConfig
		if err := json.Unmarshal([]byte(am.Spec.Config), &appCfg); err != nil {
			return errors.Wrapf(errors.WithStack(err), "failed to unmarshal config for applicationmanager %s", am.Name)
		}

		// The heuristics below are for legacy manifests only: they infer GPU
		// need from the scalar spec.requiredGpu (appCfg.RequiredGPU) and fix up
		// a SelectedGpuType that predates the compute model. New-format
		// (>= 0.12.0) manifests declare GPU need in the per-mode resource
		// matrix (spec.requiredGpu stays empty) and already carry an
		// authoritative SelectedGpuType chosen by the install-time
		// auto-selector. Running the requiredGpu-scalar heuristics against them
		// would misread RequiredGPU == "" as "no GPU needed" and wrongly clear
		// a correctly-selected GPU mode, so skip them entirely.
		if isNewComputeFormatManifest(appCfg.CfgFileVersion) {
			continue
		}

		modified := false

		if appCfg.RequiredGPU != "" {
			// App declares a GPU requirement but was installed before
			// SelectedGpuType was recorded: backfill it from the cluster's
			// gpu type so the new compute model resolves the right mode.
			if appCfg.SelectedGpuType == "" {
				appCfg.SelectedGpuType = gpuType
				modified = true
			}
		} else if appCfg.SelectedGpuType != "" && appCfg.SelectedGpuType != "cpu" {
			// App declares no GPU requirement yet carries a stale GPU
			// SelectedGpuType: older olares-cli auto-assigned the cluster's
			// single gpu type to every app it installed, cpu-only ones
			// included. It was harmless then (GPU scheduling was additionally
			// gated on a non-zero GPU requirement), but in the new compute
			// model a non-empty SelectedGpuType resolves the app to that gpu
			// mode and forces a device binding on resume — wrong for an app
			// that never needed a GPU. Clear it so the app falls back to cpu
			// mode, matching the app's effective behavior on the old version.
			appCfg.SelectedGpuType = ""
			modified = true
		}

		if !modified {
			continue
		}

		updatedConfig, err := json.Marshal(&appCfg)
		if err != nil {
			return errors.Wrapf(errors.WithStack(err), "failed to marshal updated config for %s", am.Name)
		}

		patchObj := map[string]interface{}{
			"spec": map[string]interface{}{
				"config": string(updatedConfig),
			},
		}
		patchContent, err := json.Marshal(patchObj)
		if err != nil {
			return errors.Wrapf(errors.WithStack(err), "failed to build patch for %s", am.Name)
		}

		if err := c.Patch(ctx, am, ctrlclient.RawPatch(types.MergePatchType, patchContent)); err != nil {
			return errors.Wrapf(errors.WithStack(err), "failed to patch applicationmanager %s", am.Name)
		}

		logger.Infof("backfilled GPU config for applicationmanager %s", am.Name)
		patchedCount++

	}

	logger.Infof("backfilled GPU config for %d applicationmanagers", patchedCount)
	return nil
}

// upgradeMultusCluster applies multus to the cluster: the DaemonSet and the
// network definition. Control-node work, so it goes in a control-node stage.
//
// This used to be interleaved with the per-machine half below, in the order
// DaemonSet → host unit → definition. Split across stages the host unit now
// comes first, because the per-node stage runs before the control-node one.
// That is the intended order rather than an accident of the split: the DHCP
// daemon serves IPAM for the pods the DaemonSet starts, so having it already
// installed when they come up is what the original order was working towards.
func upgradeMultusCluster() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name: "GenerateMultus",
			Desc: "Generate multus cni",
			Action: &generateMultusConfigAction{
				action.Template{
					Name: "GenerateMultus",
				},
			},
		},
		&task.LocalTask{
			Name:   "DeployMultus",
			Desc:   "Deploy multus",
			Action: new(network.DeployNetworkMultusPlugin),
			Retry:  5,
		},
		&task.LocalTask{
			Name: "GenerateMultusDefine",
			Desc: "Generate multus define",
			Action: &action.Template{
				Name:     "GenerateMultusDefine",
				Template: templates.MultusDefine,
				Dst:      path.Join(common.KubeConfigDir, templates.MultusDefine.Name()),
			},
			Retry: 5,
		},
		&task.LocalTask{
			Name:   "DeployMultusDefine",
			Desc:   "Deploy multus define",
			Action: new(network.DeployMultusDefine),
			Retry:  5,
		},
	}
}

// upgradeMultusNode installs the CNI DHCP daemon on the machine. Every node
// needs it: it serves IPAM wherever a pod might land, so a cluster that only
// installed it on the control node has it missing where it is used.
func upgradeMultusNode() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name: "GenerateMultusDhcpService",
			Desc: "Generate multus DHCP service",
			Action: &action.Template{
				Name:     "GenerateMultusDhcpService",
				Template: templates.CniDhcpService,
				Dst:      path.Join("/etc/systemd/system", templates.CniDhcpService.Name()),
			},
			Retry: 5,
		},
		&task.LocalTask{
			Name:   "EnableCniDhcpService",
			Desc:   "Enable multus CNI DHCP service",
			Action: new(network.EnableCniDhcpService),
			Retry:  5,
		},
	}
}

type generateMultusConfigAction struct {
	action.Template
}

func (a *generateMultusConfigAction) Execute(runtime connector.Runtime) error {
	kubeRuntime := runtime.(*common.KubeRuntime)
	conf := &common.KubeConf{
		Cluster: kubeRuntime.Cluster,
		Arg:     kubeRuntime.Arg,
	}

	a.Template.Template = templates.Multus
	a.Dst = filepath.Join(common.KubeConfigDir, templates.Multus.Name())
	a.Data = util.Data{
		"MultusImage": images.GetImage(runtime, conf, "multus").ImageName(),
	}

	return a.Template.Execute(runtime)
}

// createAppCommonDir makes directories on the machine it runs on, so an app
// scheduled to any node finds them there.
func createAppCommonDir() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "CreateAppCommonDir",
			Action: &storage.CreateAppCommonDir{},
		},
	}
}

type generateNetworkManagerConfigAction struct {
	common.KubeAction
}

func (a *generateNetworkManagerConfigAction) Execute(runtime connector.Runtime) error {
	cmd := `cat > /etc/NetworkManager/conf.d/20-bridge-ignore-carrier.conf  << EOF
[device-with-carrier]
match-device=type:bridge
ignore-carrier=no
EOF
`
	if _, err := runtime.GetRunner().SudoCmd(cmd, false, true); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to generate NetworkManager config")
	}

	if _, err := runtime.GetRunner().SudoCmd("nmcli general reload", false, false); err != nil {
		return err
	}

	return nil

}

// upgradeNetworkManagerConfig writes a drop-in under /etc/NetworkManager and
// reloads it, which is per-machine.
func upgradeNetworkManagerConfig() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "GenerateNetworkManagerConfig",
			Action: new(generateNetworkManagerConfigAction),
			Retry:  5,
			Delay:  5 * time.Second,
		},
	}
}

// upgradeUserReverseProxyAgent iterates over the user list and, for each
// user-space-<username> namespace that contains a reverse-proxy-agent
// deployment, sets its image to reverseProxyAgentImage. Namespaces without the
// deployment are skipped.
type upgradeUserReverseProxyAgent struct {
	common.KubeAction
}

func (u *upgradeUserReverseProxyAgent) Execute(runtime connector.Runtime) error {
	config, err := ctrl.GetConfig()
	if err != nil {
		return fmt.Errorf("failed to get rest config: %s", err)
	}

	scheme := kruntime.NewScheme()
	if err := iamv1alpha2.AddToScheme(scheme); err != nil {
		return fmt.Errorf("failed to add user scheme: %s", err)
	}
	userClient, err := ctrlclient.New(config, ctrlclient.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("failed to create client: %s", err)
	}

	client, err := kkubernetes.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("failed to create kubernetes client: %s", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Minute)
	defer cancel()
	var userList iamv1alpha2.UserList
	if err := userClient.List(ctx, &userList); err != nil {
		return fmt.Errorf("failed to list users: %s", err)
	}

	for _, user := range userList.Items {
		ns := fmt.Sprintf("user-space-%s", user.Name)

		getCtx, getCancel := context.WithTimeout(context.Background(), 1*time.Minute)
		_, err := client.AppsV1().Deployments(ns).Get(getCtx, "reverse-proxy-agent", metav1.GetOptions{})
		getCancel()
		if err != nil {
			if apierrors.IsNotFound(err) {
				logger.Infof("reverse-proxy-agent deployment not found in namespace %s, skipping", ns)
				continue
			}
			return fmt.Errorf("failed to get reverse-proxy-agent deployment in namespace %s: %v", ns, err)
		}

		if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf(
			"/usr/local/bin/kubectl set image deployment/reverse-proxy-agent agent=%s -n %s", reverseProxyAgentImage, ns), false, true); err != nil {
			return errors.Wrapf(errors.WithStack(err), "failed to upgrade reverse-proxy-agent in namespace %s", ns)
		}
		logger.Infof("reverse-proxy-agent in namespace %s upgraded to %s successfully", ns, reverseProxyAgentImage)
	}

	return nil
}

// labelIntelAMDGPUNode detects whether the current node carries an Intel
// integrated GPU or an AMD Ryzen AI Max APU and, if so, sets the corresponding
// gpu.bytetrade.io/<mode> existence label. Devices that gained Intel/AMD GPU
// support before the per-mode (multi-mode) labeling scheme existed never got
// these labels, so after an upgrade their GPU mode wouldn't be advertised to
// the scheduler. Reusing the install-time actions here backfills the labels
// without a fresh install. Both actions are idempotent and no-op on nodes
// without the respective GPU (and the AMD one additionally requires ROCm to be
// present, matching the install behavior).
//
// Both actions probe the hardware of the machine they run on and label that
// machine's Node object, so a cluster only gets fully labelled if every node
// runs them. Running them only on the control node would advertise the control
// node's GPU as the whole cluster's.
func labelIntelAMDGPUNode() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "LabelIntelGPUNode",
			Action: new(intelgpu.LabelIntelGPUs),
			Retry:  3,
			Delay:  5 * time.Second,
		},
		&task.LocalTask{
			Name:   "LabelAMDGPUNode",
			Action: new(amdgpu.UpdateNodeAMDInfo),
			Retry:  3,
			Delay:  5 * time.Second,
		},
	}
}

func upgradeUserReverseProxy() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "upgradeUserReverseProxy",
			Action: new(upgradeUserReverseProxyAgent),
			Retry:  5,
			Delay:  5 * time.Second,
		},
	}
}

func upgradeAmdDevicePlugin() []task.Interface {
	return []task.Interface{
		&task.LocalTask{Name: "upgradeAmdDevicePlugin",
			Prepare: &clusterHasGPU{modes: []string{gpu.AMDType, gpu.AmdGpuType}},
			Action:  new(amdgpu.InstallAmdPlugin), Retry: 10, Delay: 5 * time.Second},
	}
}
