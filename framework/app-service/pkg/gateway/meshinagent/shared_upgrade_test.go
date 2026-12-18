package meshinagent

import (
	"context"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestLateSharedInjection(t *testing.T) {
	ctx := context.Background()
	c := fake.NewClientBuilder().Build()
	for _, test := range []struct{ name, key, value string }{
		{"v2", security.NamespaceSharedLabel, "true"}, {"v3", constants.AppSharedLabel, constants.AppSharedTrue},
		{"ordinary", "other", "true"}, {"disabled", constants.AppSharedLabel, constants.AppSharedTrue},
	} {
		ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: test.name, Labels: map[string]string{test.key: test.value}}}
		if test.name != "disabled" {
			mesh.SecureSharedNamespace(ns)
		}
		require.NoError(t, c.Create(ctx, ns))
		selector := map[string]string{"app": "shared"}
		require.NoError(t, c.Create(ctx, &apps.Deployment{ObjectMeta: meta.ObjectMeta{Namespace: test.name, Name: "shared"}, Spec: apps.DeploymentSpec{Selector: &meta.LabelSelector{MatchLabels: selector}}}))
		pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "web", Namespace: test.name, Labels: selector}}
		if test.name == "v2" {
			always := core.ContainerRestartPolicyAlways
			pod.Spec.InitContainers = []core.Container{{Name: linkerdProxyContainerName, RestartPolicy: &always}}
		}
		require.NoError(t, c.Create(ctx, pod))
	}
	refs, err := ListSharedInjectWorkloads(ctx, c)
	require.NoError(t, err)
	require.ElementsMatch(t, []WorkloadRef{{Kind: "Deployment", Namespace: "v2", Name: "shared"}, {Kind: "Deployment", Namespace: "v3", Name: "shared"}}, refs)
	worker := NewRolloutWorker(c, NewRolloutQueue(1))
	require.NoError(t, worker.EnqueueSharedNamespace(ctx, "v3"))
	require.Empty(t, worker.pending)
	require.NoError(t, StoreMeshInjectRolloutState(ctx, c, true, "12"))
	for _, ns := range []string{"v2", "v3", "v3"} {
		require.NoError(t, worker.EnqueueSharedNamespace(ctx, ns))
	}
	require.Len(t, worker.pending, 1)
	job, ok := worker.dequeue()
	require.True(t, ok)
	require.Equal(t, "12", job.ReadyEpoch)
	require.Equal(t, []WorkloadRef{{Kind: "Deployment", Namespace: "v3", Name: "shared"}}, job.Workloads)
}
