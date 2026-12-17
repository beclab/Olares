package controllers

import (
	"fmt"
	"github.com/go-logr/logr"
	ctrl "sigs.k8s.io/controller-runtime"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSecurityNeverMutatesTerminatingNamespaceOrPolicies(t *testing.T) {
	t.Setenv("TRAFFIC_INSTALLATION_UID", "pin")
	ctx := t.Context()
	now := metav1.Now()
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "tenant", UID: "ns", DeletionTimestamp: &now, Finalizers: []string{"other.test/cleanup", "finalizers.bytetrade.io/namespaces"}}}
	np := &net.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "isolation", Namespace: ns.Name}}
	cm := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: access.Namespace, UID: "pin", Annotations: map[string]string{access.NamespacesKey: fmt.Sprintf("{%q:%q}", ns.Name, string(ns.UID)+"/false")}}}
	c := fake.NewClientBuilder().WithObjects(ns, np, cm).Build()
	logger := logr.Discard()
	r := SecurityReconciler{Client: c, Logger: &logger}
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(ns), ns))
	_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(ns)})
	require.NoError(t, err)
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(ns), ns))
	require.Equal(t, []string{"other.test/cleanup", "finalizers.bytetrade.io/namespaces"}, ns.Finalizers)
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(np), np))
}
