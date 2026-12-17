package projection

import (
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestReportAfterReadback(t *testing.T) {
	i, r := installed(t)
	ctx := t.Context()
	g := i.Registrations[0]
	out, err := i.desired(ctx, r, time.Now())
	require.NoError(t, err)
	dc := r.Dynamic.(*fake.FakeDynamicClient)
	api := dc.Resource(schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: "appaccesspolicies"}).Namespace(access.Namespace)
	check := func(o Output, phase string, count int64) {
		t.Helper()
		dc.ClearActions()
		stable, err := i.report(ctx, r, o.matched)
		require.NoError(t, err)
		require.False(t, stable)
		require.Len(t, dc.Actions(), 2)
		require.Equal(t, "status", dc.Actions()[1].GetSubresource())
		p, err := api.Get(ctx, g.Policy.GetName(), metav1.GetOptions{})
		require.NoError(t, err)
		status, _, _ := unstructured.NestedMap(p.Object, "status")
		require.Equal(t, phase, status["phase"])
		require.Equal(t, count, status["matchedInstances"])
		require.Equal(t, p.GetGeneration(), status["observedGeneration"])
		dc.ClearActions()
		stable, err = i.report(ctx, r, o.matched)
		require.NoError(t, err)
		require.True(t, stable)
		require.Len(t, dc.Actions(), 1)
	}
	check(out, "Applied", 2)
	t.Run("identity evidence cannot outlive an instance request", func(t *testing.T) {
		request := &unstructured.Unstructured{Object: object{}}
		i.Registrations[0].Request = request
		defer func() { i.Registrations[0].Request = nil }()
		_, err := i.report(ctx, r, out.matched)
		require.ErrorContains(t, err, "invalid registered request expiration")
		for _, offset := range []time.Duration{-time.Minute, time.Minute} {
			expiry := i.EvidenceUntil.Add(offset).UTC().Format(time.RFC3339)
			require.NoError(t, unstructured.SetNestedField(request.Object, expiry, "spec", "expiresAt"))
			_, err = i.report(ctx, r, out.matched)
			require.NoError(t, err)
			p, err := api.Get(ctx, g.Policy.GetName(), metav1.GetOptions{})
			require.NoError(t, err)
			until, _, err := unstructured.NestedString(p.Object, "status", "validUntil")
			require.NoError(t, err)
			require.Equal(t, min(expiry, i.EvidenceUntil.UTC().Format(time.RFC3339)), until)
		}
	})
	check(Output{}, "Blocked", 0)
	p := g.Policy.DeepCopy()
	p.SetGeneration(2)
	require.NoError(t, unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"))
	_, err = api.Update(ctx, p, metav1.UpdateOptions{})
	require.NoError(t, err)
	stable, err := i.report(ctx, r, out.matched)
	require.NoError(t, err)
	require.False(t, stable)
	check(Output{}, "Revoked", 0)
	g.Policy.SetUID("other")
	dc.ClearActions()
	stable, err = i.report(ctx, r, nil)
	require.NoError(t, err)
	require.True(t, stable)
	require.Len(t, dc.Actions(), 1)
}
