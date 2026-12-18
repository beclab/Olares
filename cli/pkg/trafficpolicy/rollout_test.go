//go:build trafficbundle

package trafficpolicy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/cli/pkg/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
	"sigs.k8s.io/yaml"
)

// Exercise the actual controller chart and readiness gate offline. The fake
// supplies API identities and status transitions, not Helm admission or a CNI.
func TestTrafficRolloutAcrossRevisions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	chart, err := loader.Load("../../../build/base-package/wizard/config/traffic-policy-controller")
	require.NoError(t, err)
	k := fake.NewSimpleClientset()
	k.PrependReactor("create", "*", func(a kt.Action) (bool, runtime.Object, error) {
		switch o := a.(kt.CreateAction).GetObject().(type) {
		case *auth.SelfSubjectReview:
			o.Status.UserInfo = auth.UserInfo{Username: "installer", UID: "installer-uid"}
			return true, o, nil
		case *core.Namespace, *core.ServiceAccount:
			o.(meta.Object).SetUID(types.UID(a.GetResource().Resource + "-uid"))
		}
		return false, nil, nil
	})
	require.Error(t, CheckPrerequisites(ctx, k))
	require.NoError(t, k.Tracker().Add(&apps.DaemonSet{ObjectMeta: meta.ObjectMeta{Name: "cilium", Namespace: "kube-system"}, Status: apps.DaemonSetStatus{DesiredNumberScheduled: 1, NumberReady: 1}}))
	require.Error(t, CheckPrerequisites(ctx, k))
	require.NoError(t, k.Tracker().Add(&apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: "coredns", Namespace: "kube-system"}, Status: apps.DeploymentStatus{AvailableReplicas: 1}}))
	require.NoError(t, WaitPrerequisites(ctx, k))
	ds := k.AppsV1().Deployments(Namespace)
	cms := k.CoreV1().ConfigMaps(Namespace)
	var prev *Rollout
	for i, hex := range []string{"a", "b"} {
		digest := "sha256:" + strings.Repeat(hex, 64)
		chart.Metadata.AppVersion = digest
		image := "beclab/app-service@" + digest
		r, err := Prepare(ctx, k, image)
		require.NoError(t, err)
		if prev != nil {
			require.Equal(t, prev.uid, r.uid)
			require.Equal(t, prev.account, r.account)
			require.ErrorContains(t, r.ready(ctx, k), "stale executor")
		}
		values, err := chartutil.ToRenderValues(chart, r.Values(), chartutil.ReleaseOptions{Name: Chart, Namespace: Namespace, Revision: i + 1, IsUpgrade: i > 0, IsInstall: i == 0}, nil)
		require.NoError(t, err)
		lookup := meshtest.NewLookup(meshtest.ControllerNamespace(string(r.uid), string(r.account)), meshtest.Account(string(r.uid), string(r.account)))
		files, err := engine.RenderWithClientProvider(chart, values, lookup)
		require.NoError(t, err)
		var d apps.Deployment
		var cm core.ConfigMap
		for _, doc := range releaseutil.SplitManifests(files[chart.Name()+"/templates/controller.yaml"]) {
			var typ meta.TypeMeta
			require.NoError(t, yaml.Unmarshal([]byte(doc), &typ))
			switch typ.Kind {
			case "Deployment":
				require.NoError(t, yaml.Unmarshal([]byte(doc), &d))
			case "ConfigMap":
				require.NoError(t, yaml.Unmarshal([]byte(doc), &cm))
			}
		}
		require.Equal(t, Name, d.Name)
		require.Equal(t, image, d.Spec.Template.Spec.Containers[0].Image)
		require.Equal(t, "traffic-policy-status", cm.Name)
		cm.UID = "receipt-a"
		cm.Annotations["meta.helm.sh/release-name"] = Chart
		cm.Annotations["meta.helm.sh/release-namespace"] = Namespace
		d.Annotations["meta.helm.sh/release-name"] = Chart
		d.Annotations["meta.helm.sh/release-namespace"] = Namespace
		d.Generation = int64(i + 1)
		if prev == nil {
			_, err = ds.Create(ctx, &d, meta.CreateOptions{})
			require.NoError(t, err)
			_, err = cms.Create(ctx, &cm, meta.CreateOptions{})
		} else {
			_, err = ds.Update(ctx, &d, meta.UpdateOptions{})
			require.NoError(t, err)
			_, err = cms.Update(ctx, &cm, meta.UpdateOptions{})
		}
		require.NoError(t, err)
		require.ErrorContains(t, r.ready(ctx, k), "not ready")
		d.Status = apps.DeploymentStatus{ObservedGeneration: d.Generation, ReadyReplicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1, Replicas: 1}
		_, err = ds.UpdateStatus(ctx, &d, meta.UpdateOptions{})
		require.NoError(t, err)
		require.NoError(t, r.Wait(ctx, k, i+1))
		if prev != nil {
			require.NotEqual(t, prev.revision, r.revision)
			require.Error(t, prev.Complete(ctx, k))
		}
		require.NoError(t, r.Complete(ctx, k))
		live, err := cms.Get(ctx, cm.Name, meta.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, r.revision, live.Annotations["access.olares.io/helm-complete"])
		prev = r
	}
	for _, a := range k.Actions() {
		require.NotEqual(t, "networkpolicies", a.GetResource().Resource)
	}
}
