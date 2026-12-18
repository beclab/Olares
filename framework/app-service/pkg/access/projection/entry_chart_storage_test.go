//go:build accessenvtest

package projection

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestEntryChartStorage(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true}
	for _, name := range []string{"envoyproxies.gateway.envoyproxy.io", "gateways.gateway.networking.k8s.io", "clienttrafficpolicies.gateway.envoyproxy.io"} {
		env.CRDDirectoryPaths = append(env.CRDDirectoryPaths, "../../../../app-gateway/.olares/config/cluster/crds/"+name+".yaml")
	}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	c, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	for _, ns := range []string{"os-gateway", "os-network", "os-mesh", "os-framework"} {
		require.NoError(t, c.Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
	}
	entries, err := entryChart(t, map[string]any{"traffic": map[string]any{"uid": "pin"}, "trafficEntry": map[string]any{"guardianImage": "beclab/linkerd-pki-guardian@sha256:" + strings.Repeat("a", 64), "listeners": true}})
	require.NoError(t, err)
	for key, obj := range entries {
		require.NoError(t, c.Create(ctx, obj, client.FieldValidation(metav1.FieldValidationStrict)), key)
	}
}
