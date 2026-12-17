package projection

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Exercise a single namespace without starting the installation manager.
type testController struct {
	Client    kubernetes.Interface
	Inventory func(context.Context, string) (*Handoff, []net.NetworkPolicy, error)
}

func (c testController) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	if req.Namespace == "" || c.Client == nil || c.Inventory == nil {
		return reconcile.Result{}, fmt.Errorf("missing namespace or inventory provider")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	h, want, err := c.Inventory(ctx, req.Namespace)
	if err != nil || h == nil {
		return reconcile.Result{}, err
	}
	if h.Name != req.Namespace {
		return reconcile.Result{}, fmt.Errorf("inventory outside requested namespace")
	}
	s := legacyStore{c.Client.NetworkingV1().NetworkPolicies(h.Name), namespaceStore{c.Client, h.Name}}
	stable, err := h.Reconcile(ctx, s, want)
	if err != nil {
		return reconcile.Result{}, err
	}
	if !stable {
		return reconcile.Result{RequeueAfter: time.Millisecond * 100}, nil
	}
	return reconcile.Result{RequeueAfter: 5 * time.Minute}, nil
}

func TestControllerHandoff(t *testing.T) {
	h, s, want := inventory(t)
	client := fake.NewClientset(&s.ns)
	req := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: h.Name, Name: "inventory"}}
	var current *Handoff
	var failure error
	c := testController{Client: client, Inventory: func(ctx context.Context, ns string) (*Handoff, []net.NetworkPolicy, error) {
		_, bounded := ctx.Deadline()
		require.True(t, bounded)
		require.Equal(t, h.Name, ns)
		return current, want, failure
	}}
	result, err := c.Reconcile(t.Context(), req)
	require.NoError(t, err)
	require.True(t, result.IsZero())
	failure = errors.New("cache not synced")
	_, err = c.Reconcile(t.Context(), req)
	require.ErrorIs(t, err, failure)
	failure = nil
	current = &Handoff{Name: "other"}
	_, err = c.Reconcile(t.Context(), req)
	require.Error(t, err)
	require.Empty(t, client.Actions())
	current = &h
	// The default fake supplies no list revision. Refuse to treat it as
	// authoritative even if it returns all objects.
	_, err = c.Reconcile(t.Context(), req)
	require.ErrorContains(t, err, "incomplete network policy list")
	for _, action := range client.Actions() {
		require.Contains(t, []string{"get", "list"}, action.GetVerb())
	}
}

func runInventory(t *testing.T, c testController, ns string) {
	t.Helper()
	req := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: ns, Name: "inventory"}}
	for range 8 {
		result, err := c.Reconcile(t.Context(), req)
		require.NoError(t, err)
		if result.RequeueAfter == 5*time.Minute {
			return
		}
	}
	t.Fatal("inventory did not converge")
}

func checkStoredBaseline(t *testing.T, c testController, ns string) {
	t.Helper()
	list, err := c.Client.NetworkingV1().NetworkPolicies(ns).List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	base, err := Baseline(ns)
	require.NoError(t, err)
	require.Equal(t, base.Spec, list.Items[0].Spec)
}
