package trafficpolicy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/beclab/Olares/cli/pkg/utils"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	helmfake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	restfake "k8s.io/client-go/rest/fake"
	kt "k8s.io/client-go/testing"
)

func TestColdStartRequiresCNIThenCurrentController(t *testing.T) {
	ctx := t.Context()
	k := fake.NewClientset()
	require.ErrorContains(t, CheckPrerequisites(ctx, k), "policy agent")
	_, err := k.AppsV1().DaemonSets("kube-system").Create(ctx, &apps.DaemonSet{
		ObjectMeta: meta.ObjectMeta{Name: "calico-node", Namespace: "kube-system", Generation: 1},
		Status:     apps.DaemonSetStatus{ObservedGeneration: 1, DesiredNumberScheduled: 1, NumberReady: 1}}, meta.CreateOptions{})
	require.NoError(t, err)
	require.Error(t, CheckPrerequisites(ctx, k))
	_, err = k.AppsV1().Deployments("kube-system").Create(ctx, &apps.Deployment{
		ObjectMeta: meta.ObjectMeta{Name: "coredns", Namespace: "kube-system"},
		Status:     apps.DeploymentStatus{AvailableReplicas: 1}}, meta.CreateOptions{})
	require.NoError(t, err)
	require.NoError(t, WaitPrerequisites(ctx, k))
	k.PrependReactor("create", "selfsubjectreviews", func(kt.Action) (bool, runtime.Object, error) {
		return true, &auth.SelfSubjectReview{Status: auth.SelfSubjectReviewStatus{UserInfo: auth.UserInfo{Username: "system:admin"}}}, nil
	})
	for _, resource := range []string{"namespaces", "serviceaccounts"} {
		k.PrependReactor("create", resource, func(a kt.Action) (bool, runtime.Object, error) {
			o := a.(kt.CreateAction).GetObject().(meta.Object)
			o.SetUID(types.UID(o.GetName() + "-id"))
			return false, nil, nil
		})
	}
	const wizard = "../../../build/base-package/wizard/config"
	ch, err := loader.Load(filepath.Join(wizard, Chart))
	require.NoError(t, err)
	image := "beclab/app-service@" + ch.Metadata.AppVersion
	r, err := Prepare(ctx, k, image)
	require.NoError(t, err)
	retry, err := Prepare(ctx, k, image)
	require.NoError(t, err)
	require.Equal(t, r.uid, retry.uid)
	require.Equal(t, r.account, retry.account)
	ns, err := k.CoreV1().Namespaces().Get(ctx, Namespace, meta.GetOptions{})
	require.NoError(t, err)
	sa, err := k.CoreV1().ServiceAccounts(Namespace).Get(ctx, Name, meta.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, string(sa.UID), ns.Annotations[executorUID])
	// Exercise the original CLI helper with the shipped chart. Discovery and
	// lookup use only the objects produced by bootstrap, never a kubeconfig.
	cfg := &action.Configuration{
		Releases: storage.Init(driver.NewMemory()), KubeClient: &helmfake.PrintingKubeClient{Out: io.Discard},
		Capabilities: chartutil.DefaultCapabilities.Copy(), Log: t.Logf,
		RESTClientGetter: bootstrapAPI{ns: ns, sa: sa},
	}
	settings := cli.New()
	var first renderedChart
	for i, rollout := range []*Rollout{r, retry} {
		version, err := NextHelmVersion(cfg.Releases)
		require.NoError(t, err)
		require.Equal(t, i+1, version)
		apply := func() error {
			return utils.UpgradeCharts(ctx, cfg, settings, Chart, filepath.Join(wizard, Chart), "", Namespace, rollout.Values(), false)
		}
		sa.UID = "replacement"
		require.ErrorContains(t, apply(), "missing or replaced traffic executor")
		sa.UID = r.account
		require.NoError(t, apply())
		saved, err := cfg.Releases.Last(Chart)
		require.NoError(t, err)
		require.Equal(t, version, saved.Version)
		require.Equal(t, rollout.Values(), saved.Config)
		files := renderedChart{"controller.yaml": saved.Manifest}
		receipt := files.object(t, "controller.yaml", "ConfigMap", "traffic-policy-status")
		require.Equal(t, strconv.Itoa(version), receipt.GetAnnotations()["revision"])
		if i == 0 {
			first = files
		}
	}
	require.Error(t, r.ready(ctx, k))
	var d apps.Deployment
	require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(first.object(t, "controller.yaml", "Deployment", Name).Object, &d))
	d.Annotations["meta.helm.sh/release-name"] = Chart
	d.Annotations["meta.helm.sh/release-namespace"] = Namespace
	d.Status = apps.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}
	_, err = k.AppsV1().Deployments(Namespace).Create(ctx, &d, meta.CreateOptions{})
	require.NoError(t, err)
	var cm core.ConfigMap
	require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(first.object(t, "controller.yaml", "ConfigMap", "traffic-policy-status").Object, &cm))
	cm.UID = "receipt"
	cm.Annotations["meta.helm.sh/release-name"] = Chart
	cm.Annotations["meta.helm.sh/release-namespace"] = Namespace
	_, err = k.CoreV1().ConfigMaps(Namespace).Create(ctx, &cm, meta.CreateOptions{})
	require.NoError(t, err)
	require.ErrorContains(t, retry.Wait(ctx, k, 2), "stale traffic receipt")
	require.NoError(t, r.Wait(ctx, k, 1))
	root := t.TempDir()
	deploy := filepath.Join(root, "os-framework", "templates", "deploy")
	require.NoError(t, os.MkdirAll(deploy, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(deploy, "traffic-controller.yaml"), []byte("controller"), 0600))
	require.Error(t, r.BindFramework(root))
	require.NoError(t, os.WriteFile(filepath.Join(deploy, "entry-channel.yaml"), []byte("entry"), 0600))
	require.NoError(t, r.BindFramework(root))
	require.True(t, r.HasFramework())
	require.Equal(t, true, r.PlatformValues()["trafficMiddleware"])
	require.Error(t, retry.Complete(ctx, k))
	require.NoError(t, r.Complete(ctx, k))
	status, err := k.CoreV1().ConfigMaps(Namespace).Get(ctx, cm.Name, meta.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, r.revision, status.Annotations["access.olares.io/helm-complete"])

	require.NoError(t, utils.UninstallCharts(cfg, Chart))
	version, err := NextHelmVersion(cfg.Releases)
	require.NoError(t, err)
	require.Equal(t, 1, version)
	require.NoError(t, utils.UpgradeCharts(ctx, cfg, settings, Chart, filepath.Join(wizard, Chart), "", Namespace, retry.Values(), false))
	reinstalled, err := cfg.Releases.Last(Chart)
	require.NoError(t, err)
	require.Equal(t, 1, reinstalled.Version)
}

type bootstrapAPI struct {
	action.RESTClientGetter
	ns *core.Namespace
	sa *core.ServiceAccount
}

func (a bootstrapAPI) ToRESTConfig() (*rest.Config, error) {
	client := restfake.CreateHTTPClient(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet {
			return nil, fmt.Errorf("unexpected lookup method %s", req.Method)
		}
		var result any
		switch req.URL.Path {
		case "/api/v1":
			result = meta.APIResourceList{GroupVersion: "v1", APIResources: []meta.APIResource{
				{Name: "namespaces", Kind: "Namespace"},
				{Name: "serviceaccounts", Kind: "ServiceAccount", Namespaced: true},
				{Name: "configmaps", Kind: "ConfigMap", Namespaced: true},
			}}
		case "/api/v1/namespaces/" + Namespace:
			ns := a.ns.DeepCopy()
			ns.TypeMeta = meta.TypeMeta{APIVersion: "v1", Kind: "Namespace"}
			result = ns
		case "/api/v1/namespaces/" + Namespace + "/serviceaccounts/" + Name:
			sa := a.sa.DeepCopy()
			sa.TypeMeta = meta.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"}
			result = sa
		case "/api/v1/namespaces/" + Namespace + "/configmaps/traffic-policy-status":
			return nil, apierrors.NewNotFound(core.Resource("configmaps"), "traffic-policy-status")
		default:
			return nil, fmt.Errorf("unexpected lookup %s", req.URL.Path)
		}
		data, err := json.Marshal(result)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	return &rest.Config{Host: "https://fixture.invalid", Transport: client.Transport}, nil
}
