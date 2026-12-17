//go:build accessenvtest

package access

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	core "k8s.io/api/core/v1"
	extensions "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Exercise Helm's actual ownership, patch and rollback paths without an
// external kubeconfig. Only the access portion of settings is under test.
func TestAccessHelmLifecycle(t *testing.T) {
	t.Run("install", func(t *testing.T) { checkHelmLifecycle(t, false) })
	t.Run("upgrade", func(t *testing.T) { checkHelmLifecycle(t, true) })
}

func checkHelmLifecycle(t *testing.T, fromRelease bool) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false)}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	cs, err := extensions.NewForConfig(cfg)
	require.NoError(t, err)
	config, err := clientcmd.NewClientConfigFromBytes(env.KubeConfig)
	require.NoError(t, err)
	getter := genericclioptions.NewTestConfigFlags().WithClientConfig(config).WithDiscoveryClient(memory.NewMemCacheClient(cs.Discovery()))
	helm := new(action.Configuration)
	require.NoError(t, helm.Init(getter, "default", "memory", t.Logf))
	settings := func() *chart.Chart {
		t.Helper()
		ch := &chart.Chart{Metadata: &chart.Metadata{Name: "settings"}}
		for _, def := range definitions(t) {
			name := def.Name + ".yaml"
			data, err := os.ReadFile(crdDir + name)
			require.NoError(t, err)
			ch.Templates = append(ch.Templates, &chart.File{Name: "templates/crds/" + name, Data: data})
		}
		// Represent the unrelated resources retained across revisions.
		ch.Templates = append(ch.Templates, &chart.File{Name: "templates/base.yaml", Data: []byte("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings-base}\n")})
		return ch
	}
	first := settings()
	if fromRelease {
		// The released chart has none of the access APIs.
		first.Templates = first.Templates[len(first.Templates)-1:]
	}
	install := action.NewInstall(helm)
	install.ReleaseName, install.Namespace = "settings", "default"
	_, err = install.Run(first, nil)
	require.NoError(t, err)
	upgrade := func() {
		t.Helper()
		run := action.NewUpgrade(helm)
		run.Namespace = "default"
		_, err := run.Run("settings", settings(), nil)
		require.NoError(t, err)
	}
	if fromRelease {
		upgrade()
	}
	c := cs.ApiextensionsV1().CustomResourceDefinitions()
	ctx := t.Context()
	uids := map[string]types.UID{}
	for _, def := range definitions(t) {
		current, err := c.Get(ctx, def.Name, metav1.GetOptions{})
		require.NoError(t, err)
		uids[def.Name] = current.UID
		require.Equal(t, "settings", current.Annotations["meta.helm.sh/release-name"])
		require.Equal(t, "keep", current.Annotations["helm.sh/resource-policy"])
	}
	require.Eventually(t, func() bool {
		list, err := cs.Discovery().ServerResourcesForGroupVersion(Group + "/" + Version)
		if err != nil {
			return false
		}
		found := 0
		for _, r := range list.APIResources {
			if _, ok := uids[r.Name+"."+Group]; ok {
				found++
			}
		}
		return found == len(uids)
	}, 10*time.Second, 100*time.Millisecond)
	objects, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	require.NoError(t, objects.Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: Namespace}}))
	release := desktopRelease(t)
	caps, found, err := unstructured.NestedSlice(release.Set.Object, "spec", "capabilities")
	require.NoError(t, err)
	require.True(t, found)
	caps = append(caps, map[string]any{"name": "preflight", "method": "OPTIONS", "path": "/app-service/v1/systemenvs"})
	require.NoError(t, unstructured.SetNestedSlice(release.Set.Object, caps, "spec", "capabilities"))
	items := []*unstructured.Unstructured{release.Set, release.Policy}
	for _, item := range items {
		item.SetUID("")
		require.NoError(t, objects.Create(ctx, item))
	}
	require.NoError(t, unstructured.SetNestedField(release.Policy.Object, "Revoked", "spec", "desiredState"))
	require.NoError(t, objects.Update(ctx, release.Policy))
	verify := func() {
		t.Helper()
		for name, uid := range uids {
			live, err := c.Get(ctx, name, metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, uid, live.UID)
		}
		for _, obj := range items {
			live := new(unstructured.Unstructured)
			live.SetGroupVersionKind(obj.GroupVersionKind())
			require.NoError(t, objects.Get(ctx, client.ObjectKeyFromObject(obj), live))
			require.Equal(t, obj.GetUID(), live.GetUID())
			require.Equal(t, obj.Object["spec"], live.Object["spec"])
		}
	}
	upgrade()
	verify()
	rollback := action.NewRollback(helm)
	rollback.Version = 1
	require.NoError(t, rollback.Run("settings"))
	verify()
	upgrade()
	verify()
}
