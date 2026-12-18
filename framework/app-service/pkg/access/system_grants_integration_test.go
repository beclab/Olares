package access

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Verify defaulting and persistence against the three CRDs shipped by the installer.
func TestBuiltinGrantsWithAPIServer(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set")
	}
	const dir = "../../.olares/config/cluster/crds/"
	env := &envtest.Environment{
		UseExistingCluster:    ptr.To(false),
		ErrorIfCRDPathMissing: true,
		CRDDirectoryPaths: []string{
			dir + "appcapabilitysets.access.olares.io.yaml",
			dir + "appaccessrequests.access.olares.io.yaml",
			dir + "appaccesspolicies.access.olares.io.yaml",
		},
	}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	ctx := t.Context()
	k, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	_, err = k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: Namespace}}, meta.CreateOptions{})
	require.NoError(t, err)
	dc, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	r := Registry{Client: k, Dynamic: dc}
	d, err := builtins()
	require.NoError(t, err)
	read := func() Catalog {
		c, err := r.Catalog(ctx)
		require.NoError(t, err)
		require.Empty(t, c.Requests)
		return c
	}
	pending, err := r.ensureBuiltins(ctx, d, read(), builtinInventory{})
	require.NoError(t, err)
	require.False(t, pending)
	c := read()
	require.Len(t, c.Sets, 10)
	require.Len(t, c.Policies, 26)
	pending, err = r.ensureBuiltins(ctx, d, c, builtinInventory{})
	require.NoError(t, err)
	require.False(t, pending)
	require.Equal(t, c, read())

	const name = "wizard-auth-access"
	p := c.Policies[name]
	require.NotNil(t, p)
	require.NoError(t, unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"))
	_, err = r.resource("appaccesspolicies").Update(ctx, p, meta.UpdateOptions{})
	require.NoError(t, err)
	_, err = r.ensureBuiltins(ctx, d, read(), builtinInventory{})
	require.ErrorContains(t, err, name)
	after := read().Policies[name]
	require.Equal(t, p.GetUID(), after.GetUID())
	require.Equal(t, "Revoked", stringAt(after, "spec", "desiredState"))
}
