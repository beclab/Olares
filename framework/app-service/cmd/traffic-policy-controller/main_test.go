package main

import (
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
	for _, args := range [][]string{nil, {"access-approver"}, {"access-issuer"}} {
		require.ErrorIs(t, start(t.Context(), args, rest.InClusterConfig), rest.ErrNotInCluster)
	}
	for _, args := range [][]string{{"publish"}, {"access-registrar"}, {"publish", "extra"}} {
		require.ErrorContains(t, start(t.Context(), args, nil), "usage:")
	}
}
