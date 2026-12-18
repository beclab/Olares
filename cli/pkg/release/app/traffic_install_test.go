//go:build trafficbundle && accessenvtest

package app_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/cache"
	corecommon "github.com/beclab/Olares/cli/pkg/core/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/util"
	"github.com/beclab/Olares/cli/pkg/internal/meshtest"
	"github.com/beclab/Olares/cli/pkg/release/app"
	"github.com/beclab/Olares/cli/pkg/terminus"
	policy "github.com/beclab/Olares/cli/pkg/trafficpolicy"
	"github.com/beclab/Olares/cli/pkg/utils"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/releaseutil"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	extensions "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"
)

type freshRuntime struct {
	connector.Runtime
	dir string
}

// Keep PrepareAppValues' public address lookup inside the fixture.
type freshHost struct{ connector.Host }

func (freshHost) SudoPrefixIfNecessary(cmd string) string { return cmd }
func (freshHost) CmdExtWithContext(context.Context, string, bool, bool) (string, error) {
	return "127.0.0.1", nil
}
func (freshRuntime) GetRunner() *connector.Runner { return &connector.Runner{Host: freshHost{}} }
func (r freshRuntime) GetInstallerDir() string    { return r.dir }
func (freshRuntime) GetSystemInfo() connector.Systems {
	return &connector.SystemInfo{HostInfo: &connector.HostInfo{OsType: corecommon.Linux}}
}

// Exercise the standard CLI actions on an empty access registry. The framework
// chart must resolve the settings-owned CRDs before any workload hooks run.
func TestTrafficFreshInstall(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	root, err := filepath.Abs("../../../..")
	require.NoError(t, err)
	t.Chdir(root)
	binary := meshtest.BuildController(t, "framework/app-service")
	run := freshRuntime{dir: t.TempDir()}
	require.NoError(t, app.NewManager(root, run.dir).Package())
	charts := filepath.Join(run.dir, "wizard/config")
	require.NoError(t, util.ReplaceInFile(filepath.Join(charts, "settings/templates/terminus_cr.yaml"), "#__VERSION__", "1.12.9"))

	// These IAM APIs precede the account chart in a fresh installation.
	env := &envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true}
	for _, name := range []string{"users", "syncs", "globalrolebindings"} {
		env.CRDDirectoryPaths = append(env.CRDDirectoryPaths, filepath.Join(root,
			"cli/pkg/kubesphere/plugins/files/build/ks-core-config/crds/iam.kubesphere.io_"+name+".yaml"))
	}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	api, err := url.Parse(cfg.Host)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", api.Hostname())
	home := t.TempDir()
	kube := filepath.Join(home, "config")
	require.NoError(t, os.WriteFile(kube, env.KubeConfig, 0600))
	t.Setenv("HOME", home)
	t.Setenv("KUBECONFIG", kube)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("HELM_KUBECONTEXT", "")
	t.Setenv("HELM_KUBEAPISERVER", cfg.Host)
	t.Setenv("HELM_KUBETOKEN", "")
	t.Setenv("HELM_DRIVER", "secret")
	actual, err := ctrl.GetConfig()
	require.NoError(t, err)
	require.Equal(t, strings.TrimSuffix(cfg.Host, "/"), strings.TrimSuffix(actual.Host, "/"))
	require.Equal(t, cfg.CAData, actual.CAData)
	cs, err := extensions.NewForConfig(cfg)
	require.NoError(t, err)
	crds := cs.ApiextensionsV1().CustomResourceDefinitions()
	names := []string{"appcapabilitysets", "appaccessrequests", "appaccesspolicies"}
	for _, name := range names {
		_, err := crds.Get(t.Context(), name+".access.olares.io", metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "unexpected initial state for %s: %v", name, err)
	}

	input := common.KubeAction{KubeConf: &common.KubeConf{Arg: &common.Argument{
		User:    &common.User{UserName: "alice", DomainName: "example.test", Email: "alice@example.test"},
		Storage: &common.Storage{}, GPU: &common.GPU{}, NetworkSettings: &common.NetworkSettings{},
	}}}
	require.NoError(t, (&terminus.SetAccountValues{KubeAction: input}).Execute(run))
	require.NoError(t, (&terminus.InstallAccount{}).Execute(run))
	require.NoError(t, (&terminus.SetSettingsValues{KubeAction: input}).Execute(run))
	require.NoError(t, (&terminus.InstallSettings{KubeAction: input}).Execute(run))
	direct, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	owner := new(unstructured.Unstructured)
	owner.SetAPIVersion("iam.kubesphere.io/v1alpha2")
	owner.SetKind("User")
	require.NoError(t, direct.Get(t.Context(), client.ObjectKey{Name: "alice"}, owner))
	require.NotEmpty(t, owner.GetUID())
	for _, name := range []string{"user-space-alice", "user-system-alice"} {
		var ns core.Namespace
		require.NoError(t, direct.Get(t.Context(), client.ObjectKey{Name: name}, &ns))
		require.Equal(t, string(owner.GetUID()), ns.Labels["access.olares.io/tenant-uid"])
	}
	helm, _, err := utils.InitConfig(cfg, "default")
	require.NoError(t, err)
	for _, name := range []string{common.ChartNameAccount, common.ChartNameSettings} {
		current, err := helm.Releases.Last(name)
		require.NoError(t, err)
		require.Equal(t, 1, current.Version)
		require.Equal(t, release.StatusDeployed, current.Info.Status)
	}
	resources, err := cs.Discovery().ServerResourcesForGroupVersion("access.olares.io/v1alpha2")
	require.NoError(t, err)
	var endpoints []string
	for _, resource := range resources.APIResources {
		endpoints = append(endpoints, resource.Name)
	}
	for _, name := range names {
		def, err := crds.Get(t.Context(), name+".access.olares.io", metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, common.ChartNameSettings, def.Annotations["meta.helm.sh/release-name"])
		require.Equal(t, "keep", def.Annotations["helm.sh/resource-policy"])
		require.Equal(t, []string{"v1alpha2"}, def.Status.StoredVersions)
		require.Contains(t, endpoints, name)
		require.Contains(t, endpoints, name+"/status")
	}

	// Run the same action that gates the system charts on Linux and macOS.
	k, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	meshtest.NetworkPrerequisites(t, ctx, k)
	input.PipelineCache = cache.NewCache()
	result := make(chan error, 1)
	go func() { result <- (&terminus.InstallTrafficPolicy{KubeAction: input}).Execute(run) }()
	controller := meshtest.StartController(t, ctx, cfg, k, binary, result, "")
	require.Equal(t, "1", controller.Revision)
	require.Eventually(t, func() bool { return controller.Probe() == 200 }, 30*time.Second, 100*time.Millisecond)
	deployments := k.AppsV1().Deployments(policy.Namespace)
	d, err := deployments.Get(ctx, policy.Name, metav1.GetOptions{})
	require.NoError(t, err)
	d.Status = apps.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}
	_, err = deployments.UpdateStatus(ctx, d, metav1.UpdateOptions{})
	require.NoError(t, err)
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, terminus.RequireTrafficRollout(input.PipelineCache))
	ns, err := k.CoreV1().Namespaces().Get(ctx, policy.Namespace, metav1.GetOptions{})
	require.NoError(t, err)

	// Use a server-backed Helm dry run so lookup sees real CRD conditions.
	// Envtest has no nodes to execute the platform and framework hook Jobs.
	var entry core.ConfigMap
	for _, name := range []string{common.ChartNameOSPlatform, common.ChartNameOSFramework} {
		actions, _, err := utils.InitConfig(cfg, name)
		require.NoError(t, err)
		chart, err := loader.Load(filepath.Join(charts, name))
		require.NoError(t, err)
		install := action.NewInstall(actions)
		install.ReleaseName, install.Namespace = name, name
		install.DryRun, install.DryRunOption = true, "server"
		out, err := install.RunWithContext(t.Context(), chart, map[string]any{"rootPath": "/data", "sharedlib": "/lib"})
		require.NoError(t, err)
		require.NotEmpty(t, out.Manifest)
		if name == common.ChartNameOSFramework {
			require.Contains(t, out.Manifest, "name: access-storage.olares.io")
			for _, manifest := range releaseutil.SplitManifests(out.Manifest) {
				var obj struct {
					metav1.TypeMeta
					Metadata metav1.ObjectMeta
				}
				require.NoError(t, yaml.Unmarshal([]byte(manifest), &obj))
				if obj.Kind == "ConfigMap" && obj.Metadata.Name == "olares-entry-release" {
					require.Empty(t, entry.Name)
					require.NoError(t, yaml.Unmarshal([]byte(manifest), &entry))
				}
			}
		}
	}
	// Only publish the Entry record from the dry run. Helm normally sets
	// these ownership annotations when it creates the framework resources.
	require.Equal(t, common.ChartNameOSFramework, entry.Namespace)
	require.Equal(t, string(ns.UID), entry.Annotations["access.olares.io/installation"])
	require.Regexp(t, "^beclab/l4-bfl-proxy@sha256:[a-f0-9]{64}$", entry.Data["proxyImage"])
	entry.Annotations["meta.helm.sh/release-name"] = common.ChartNameOSFramework
	entry.Annotations["meta.helm.sh/release-namespace"] = common.NamespaceOsFramework
	require.NoError(t, direct.Create(ctx, &entry))

	require.NoError(t, (&terminus.InstallBFL{KubeAction: input}).Execute(run))
	bfl, err := k.AppsV1().StatefulSets("user-space-alice").Get(ctx, "bfl", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "launcher-alice", bfl.Annotations["meta.helm.sh/release-name"])
	var proxy string
	for _, container := range bfl.Spec.Template.Spec.Containers {
		for _, env := range container.Env {
			if env.Name == "TRAFFIC_ENTRY_L4_IMAGE" {
				proxy = env.Value
			}
		}
	}
	require.Equal(t, entry.Data["proxyImage"], proxy)

	// Envtest has no StatefulSet controller or scheduler. PrepareAppValues
	// needs the node of the first BFL pod and the installed volume metadata.
	template := bfl.Spec.Template.DeepCopy()
	pod := &core.Pod{ObjectMeta: template.ObjectMeta, Spec: template.Spec}
	pod.Name, pod.Namespace, pod.Spec.NodeName = "bfl-0", bfl.Namespace, "test-node"
	require.Equal(t, "enabled", pod.Annotations["linkerd.io/inject"])
	require.ErrorContains(t, direct.Create(ctx, pod.DeepCopy(), client.DryRunAll), "olares-mesh-transport")
	// Model the native sidecar that the Linkerd injector adds before admission.
	require.Equal(t, "true", pod.Annotations["config.linkerd.io/proxy-enable-native-sidecar"])
	pod.Labels["linkerd.io/control-plane-ns"] = "os-mesh"
	pod.Annotations["linkerd.io/proxy-version"] = "test"
	pod.Spec.InitContainers = append(pod.Spec.InitContainers, core.Container{
		Name: "linkerd-proxy", Image: "test", RestartPolicy: ptr.To(core.ContainerRestartPolicyAlways),
		Ports: []core.ContainerPort{{ContainerPort: 4143, Protocol: core.ProtocolTCP}},
	})
	require.NoError(t, direct.Create(ctx, pod))
	input.ModuleCache = cache.NewCache()
	require.NoError(t, (&terminus.PrepareAppValues{KubeAction: input}).Execute(run))
	require.NoError(t, (&terminus.InstallApps{KubeAction: input}).Execute(run))
	tenant, _, err := utils.InitConfig(cfg, bfl.Namespace)
	require.NoError(t, err)
	for _, name := range []string{"launcher-alice", "auth", "system-apps", "wizard"} {
		rel, err := tenant.Releases.Last(name)
		require.NoError(t, err)
		require.Equal(t, 1, rel.Version, name)
		require.Equal(t, release.StatusDeployed, rel.Info.Status, name)
	}
	desktop, err := k.AppsV1().Deployments(bfl.Namespace).Get(ctx, "olares-app-deployment", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "system-apps", desktop.Annotations["meta.helm.sh/release-name"])
	var enabled []string
	for _, c := range desktop.Spec.Template.Spec.Containers {
		for _, env := range c.Env {
			if (env.Name == "TRAFFIC_MARKET_OPEN" || env.Name == "TRAFFIC_DESKTOP_READ") && env.Value == "true" {
				enabled = append(enabled, env.Name)
			}
		}
	}
	require.ElementsMatch(t, []string{"TRAFFIC_MARKET_OPEN", "TRAFFIC_DESKTOP_READ"}, enabled)
}
