package provider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRegistryPodCIDRsUsesCalicoWorkloadPools(t *testing.T) {
	pool := func(name, cidr string, uses ...string) *unstructured.Unstructured {
		object := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "crd.projectcalico.org/v1",
			"kind":       "IPPool",
			"metadata":   map[string]any{"name": name},
			"spec":       map[string]any{"cidr": cidr},
		}}
		if len(uses) > 0 {
			require.NoError(t, unstructured.SetNestedStringSlice(object.Object, uses, "spec", "allowedUses"))
		}
		return object
	}
	reader := fake.NewClientBuilder().WithRuntimeObjects(
		pool("workload", "172.20.0.5/16", "Workload", "Tunnel"),
		pool("legacy", "172.21.0.0/16"),
		pool("duplicate", "172.20.0.0/16"),
		pool("tunnel", "172.22.0.0/16", "Tunnel"),
		pool("catch-all", "0.0.0.0/0"),
	).Build()

	require.Equal(t, []string{"172.20.0.0/16", "172.21.0.0/16"}, registryPodCIDRs(context.Background(), reader))
}
