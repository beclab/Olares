package terminus

import (
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"testing"
)

func TestMiddlewarePrerequisites(t *testing.T) {
	ctx := t.Context()
	c := fake.NewClientBuilder().Build()
	check := func(want, invalid bool) {
		t.Helper()
		ok, err := middlewarePrerequisites(ctx, c)
		require.Equal(t, want, ok)
		require.Equal(t, invalid, err != nil)
	}
	check(false, false)
	injector := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: "linkerd-proxy-injector", Namespace: "os-mesh", UID: "injector", Generation: 2}, Status: apps.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1}}
	require.NoError(t, c.Create(ctx, injector))
	check(false, false)
	injector.Status.ObservedGeneration = 2
	require.NoError(t, c.Status().Update(ctx, injector))
	check(false, false)
	s := &core.Secret{ObjectMeta: meta.ObjectMeta{Name: "pgcluster-admin", Namespace: "os-platform", UID: "bootstrap"}}
	require.NoError(t, c.Create(ctx, s))
	check(false, true)
	s.Data = map[string][]byte{"user": []byte("fixture"), "password": []byte("fixture")}
	require.NoError(t, c.Update(ctx, s))
	check(true, false)
}
