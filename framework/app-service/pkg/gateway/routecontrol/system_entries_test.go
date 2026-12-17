package routecontrol

import (
	"testing"
	"time"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestSeedSystemEntries(t *testing.T) {
	scheme := testScheme(t)
	require.NoError(t, iam.AddToScheme(scheme))
	owner := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", UID: "alice-id", Annotations: map[string]string{"bytetrade.io/zone": "alice.example.org"}}}
	guest := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "bob", UID: "bob-id", Annotations: map[string]string{"bytetrade.io/is-ephemeral": "true", "bytetrade.io/creator": "alice"}}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(owner, guest).Build()
	ctx := t.Context()
	for _, u := range []*iam.User{owner, guest} {
		ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-" + u.Name}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
		require.NoError(t, c.Create(ctx, ns))
		seed := func() {
			_, err := seedSystemEntries(ctx, c, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(u)})
			require.NoError(t, err)
		}
		list := func() []srr.SharedRouteRegistry {
			var l srr.SharedRouteRegistryList
			require.NoError(t, c.List(ctx, &l, client.InNamespace(ns.Name)))
			return l.Items
		}
		seed()
		require.Empty(t, list())
		ns.Labels = map[string]string{entryNamespaceLabel: "true"}
		require.NoError(t, c.Update(ctx, ns))
		seed()
		before := list()
		seed()
		require.ElementsMatch(t, before, list())
		if u == owner {
			require.Len(t, before, 13)
			continue
		}
		require.Len(t, before, 1)
		r := before[0]
		require.Equal(t, []string{"wizard-bob.alice.example.org", "wizard-bob.alice.olares.local"}, r.Spec.HostPatterns)
		b, err := entryOwner(ctx, c, "bob")
		require.NoError(t, err)
		require.Equal(t, owner.UID, b.CreatorUID)
		r.UID, r.Generation = "r", 1
		b.Generation, b.Until, b.NamespaceUID, b.ServiceUID = 1, time.Now().Add(time.Hour), "ns", "svc"
		p, err := b.compile(&r, time.Now())
		require.NoError(t, err)
		require.Nil(t, p.auth)
		r.Name = "sys-desktop"
		_, err = b.compile(&r, time.Now())
		require.Error(t, err)
		require.NoError(t, c.Delete(ctx, owner))
		_, err = entryOwner(ctx, c, "bob")
		require.Error(t, err)
	}
}
