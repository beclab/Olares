package controllers

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestApplicationAccountBackfill(t *testing.T) {
	ctx := t.Context()
	account := &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "system-frontend", Namespace: "user-space-alice", UID: "first"}}
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: account.Namespace, UID: "work"}}
	d.Spec.Template.Spec.ServiceAccountName = account.Name
	a := map[string]string{}
	r := ApplicationReconciler{Client: fake.NewClientBuilder().WithObjects(account).Build()}
	t.Setenv("TRAFFIC_INSTALLATION_UID", "")
	require.NoError(t, r.bindAccessAccount(ctx, d, a))
	require.Empty(t, a)
	t.Setenv("TRAFFIC_INSTALLATION_UID", "platform")
	require.NoError(t, r.bindAccessAccount(ctx, d, a))
	require.Equal(t, "work", a[access.WorkloadKey])
	require.Equal(t, "first", a[access.AccountKey])
	account.UID = "other"
	r.Client = fake.NewClientBuilder().WithObjects(account).Build()
	require.NoError(t, r.bindAccessAccount(ctx, d, a))
	require.Equal(t, "first", a[access.AccountKey])
	s := &apps.StatefulSet{ObjectMeta: metav1.ObjectMeta{Namespace: d.Namespace, UID: "next"}}
	s.Spec.Template = d.Spec.Template
	require.NoError(t, r.bindAccessAccount(ctx, s, a))
	require.Equal(t, "other", a[access.AccountKey])
	d.Spec.Template.Spec.ServiceAccountName = "missing"
	require.Error(t, r.bindAccessAccount(ctx, d, a))
	d.Spec.Template.Spec.ServiceAccountName = "default"
	require.NoError(t, r.bindAccessAccount(ctx, d, a))
	require.NotContains(t, a, access.AccountKey)
}
