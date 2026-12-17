package projection

import (
	"fmt"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestLegacyWriterHandoff(t *testing.T) {
	ctx := t.Context()
	h, _, _ := inventory(t)
	cm := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: access.Namespace, UID: "release", Annotations: map[string]string{access.NamespacesKey: fmt.Sprintf("{%q:%q}", h.Name, string(h.UID)+"/false")}}}
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: h.Name, UID: h.UID}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	t.Setenv("TRAFFIC_INSTALLATION_UID", "release")
	r := fake.NewClientBuilder().WithObjects(cm, ns).Build()
	got, err := Relinquished(ctx, r, h.Name)
	require.NoError(t, err)
	require.True(t, got)
	got, err = Relinquished(ctx, r, "untouched")
	require.NoError(t, err)
	require.False(t, got)
	ns.UID = "replaced"
	_, err = Relinquished(ctx, fake.NewClientBuilder().WithObjects(cm, ns).Build(), h.Name)
	require.ErrorContains(t, err, "identity changed")
	_, err = Relinquished(ctx, fake.NewClientBuilder().Build(), h.Name)
	require.Error(t, err)
	t.Setenv("TRAFFIC_INSTALLATION_UID", "other")
	_, err = Relinquished(ctx, r, h.Name)
	require.ErrorContains(t, err, "unavailable")
}
