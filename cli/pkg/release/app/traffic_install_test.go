//go:build trafficbundle && accessenvtest

package app_test

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/common"
	corecommon "github.com/beclab/Olares/cli/pkg/core/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/util"
	"github.com/beclab/Olares/cli/pkg/release/app"
	"github.com/beclab/Olares/cli/pkg/terminus"
	"github.com/beclab/Olares/cli/pkg/utils"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/release"
	core "k8s.io/api/core/v1"
	extensions "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

type freshRuntime struct {
	connector.Runtime
	dir string
}

func (r freshRuntime) GetInstallerDir() string { return r.dir }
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
		Storage: &common.Storage{}, NetworkSettings: &common.NetworkSettings{},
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

	// Use a server-backed Helm dry run so lookup sees real CRD conditions.
	// Envtest has no nodes to execute the platform and framework hook Jobs.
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
		}
	}
}
