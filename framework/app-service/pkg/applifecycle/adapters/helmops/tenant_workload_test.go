package helmops_test

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/helmops"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/ports"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestSharedStopResumeIsolation(t *testing.T) {
	am := baseAM(t, "notes")
	am.Spec.AppNamespace = "user-space-user-x"
	am.Spec.Config = `{"APIVersion":"v2","AppName":"notes","Namespace":"user-space-user-x","OwnerName":"user-x","SubCharts":[{"Name":"storage","Shared":true}]}`
	am.Annotations[api.AppStopAllKey] = "true"
	am.Annotations[api.AppResumeAllKey] = "true"
	c := testutil.NewFakeClient(am)
	targets := []client.ObjectKey{
		{Name: "notes", Namespace: am.Spec.AppNamespace},
		{Name: "other", Namespace: am.Spec.AppNamespace},
		{Name: "notes", Namespace: "user-space-user-y"},
		{Name: "storage", Namespace: "storage-shared"},
	}
	for _, key := range targets {
		meta := metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}
		require.NoError(t, c.Create(t.Context(), &apps.Deployment{ObjectMeta: meta, Spec: apps.DeploymentSpec{Replicas: ptr.To(int32(1))}}))
		require.NoError(t, c.Create(t.Context(), &apps.StatefulSet{ObjectMeta: meta, Spec: apps.StatefulSetSpec{Replicas: ptr.To(int32(1))}}))
	}
	check := func(expected []int32) {
		t.Helper()
		for i, key := range targets {
			var d apps.Deployment
			var s apps.StatefulSet
			require.NoError(t, c.Get(t.Context(), key, &d))
			require.NoError(t, c.Get(t.Context(), key, &s))
			require.Equal(t, expected[i], *d.Spec.Replicas, key.String())
			require.Equal(t, expected[i], *s.Spec.Replicas, key.String())
		}
	}
	require.NoError(t, helmops.SuspendV1AppOrV2Client(t.Context(), c, am))
	check([]int32{0, 1, 1, 1})
	require.NoError(t, helmops.ResumeV1AppOrV2AppClient(t.Context(), c, am))
	check([]int32{1, 1, 1, 1})
	ops := helmops.New(c, &rest.Config{})
	req := ports.WorkloadRequest{AM: am}
	require.NoError(t, ops.Stop(t.Context(), req).Err)
	check([]int32{0, 1, 1, 0})
	require.NoError(t, ops.WaitForPodsGone(t.Context(), req).Err)
	require.NoError(t, ops.Resume(t.Context(), req).Err)
	check([]int32{1, 1, 1, 1})
	latest := am.DeepCopy()
	require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(am), latest))
	require.NotContains(t, latest.Annotations, api.AppStopAllKey)
	require.NotContains(t, latest.Annotations, api.AppResumeAllKey)
	require.NoError(t, c.Create(t.Context(), &core.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: am.Spec.AppNamespace, Name: "client"}}))
	pods, err := helmops.ListAppPods(am, c)
	require.NoError(t, err)
	require.Len(t, pods, 1)
}
