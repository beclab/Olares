package access

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func applyRelease(t *testing.T, r Registry, a Authority, spec SystemRelease, pending func()) (*SystemRelease, error) {
	t.Helper()
	ctx := t.Context()
	set, err := r.create(ctx, "appcapabilitysets", spec.Set)
	require.NoError(t, err)
	if pending != nil {
		pending()
	}
	policy, err := r.create(ctx, "appaccesspolicies", spec.Policy)
	require.NoError(t, err)
	c := Catalog{Sets: map[string]*unstructured.Unstructured{set.GetName(): set}, Policies: map[string]*unstructured.Unstructured{policy.GetName(): policy}}
	if err = r.Bind(ctx, a, c); err != nil {
		return nil, err
	}
	set, policy = c.Sets[set.GetName()], c.Policies[policy.GetName()]
	require.True(t, Published(set))
	require.True(t, Published(policy))
	require.Equal(t, string(set.GetUID()), stringAt(policy, "status", "publication", "targetUID"))
	require.NoError(t, r.Bind(ctx, a, c))
	require.Same(t, set, c.Sets[set.GetName()])
	require.Same(t, policy, c.Policies[policy.GetName()])
	return &SystemRelease{Set: set, Policy: policy}, nil
}

func TestNoRebindingOrInstancePublication(t *testing.T) {
	r, _, dc := testRegistry(t)
	s := desktopRelease(t)
	require.NoError(t, unstructured.SetNestedField(s.Set.Object, "former", "status", "publication", "uid"))
	c := Catalog{Sets: map[string]*unstructured.Unstructured{s.Set.GetName(): s.Set}, Policies: map[string]*unstructured.Unstructured{s.Policy.GetName(): s.Policy}}
	require.NoError(t, r.Bind(t.Context(), Authority{}, c))
	require.False(t, Published(s.Set))
	require.False(t, Published(s.Policy))
	require.NoError(t, unstructured.SetNestedField(s.Set.Object, string(s.Set.GetUID()), "status", "publication", "uid"))
	unstructured.RemoveNestedField(s.Policy.Object, "spec", "system")
	require.NoError(t, unstructured.SetNestedField(s.Policy.Object, "req", "spec", "requestRef"))
	require.NoError(t, r.Bind(t.Context(), Authority{}, c))
	require.Empty(t, dc.Actions())
}
