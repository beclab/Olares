package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
)

func TestRequireInClusterInstallation(t *testing.T) {
	t.Setenv("TRAFFIC_INSTALLATION_UID", "")
	require.ErrorContains(t, start(t.Context(), nil, nil), "missing installation identity")
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("TRAFFIC_INSTALLATION_UID", "uid")
	t.Setenv("EXECUTOR_UID", "sa")
	t.Setenv("RELEASE_REVISION", "revision")
	t.Setenv("HELM_INSTALLER", "system:admin")
	require.ErrorIs(t, start(t.Context(), nil, rest.InClusterConfig), rest.ErrNotInCluster)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cfg := &rest.Config{Host: "https://127.0.0.1:1"}
	require.ErrorIs(t, start(ctx, nil, func() (*rest.Config, error) { return cfg, nil }), context.Canceled)
	require.Equal(t, float32(60), cfg.QPS)
	require.Equal(t, 120, cfg.Burst)
	for _, args := range [][]string{{"access-approver"}, {"access-issuer"}, {"publish"}, {"access-registrar"}, {"publish", "extra"}} {
		require.ErrorContains(t, start(t.Context(), args, nil), "usage:")
	}
}
