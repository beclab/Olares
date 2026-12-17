package k8sstore_test

import (
	"context"
	"errors"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/k8sstore"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type concurrentOperation struct{ client.Client }

func (c concurrentOperation) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	var newer appv1.ApplicationManager
	if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &newer); err != nil {
		return err
	}
	newer.Annotations["keep"] = "new"
	if err := c.Update(ctx, &newer); err != nil {
		return err
	}
	err := c.Client.Patch(ctx, obj, patch, opts...)
	if err != nil {
		return errors.New("fixture-sensitive")
	}
	return nil
}

func TestLegacyCredentialCleanup(t *testing.T) {
	ctx := t.Context()
	am := &appv1.ApplicationManager{ObjectMeta: metav1.ObjectMeta{Name: "release", Annotations: map[string]string{api.AppTokenKey: "fixture-sensitive", "keep": "old"}}}
	c := testutil.NewFakeClient(am)
	err := k8sstore.RemoveLegacyCredentials(ctx, concurrentOperation{c})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "fixture-sensitive")
	require.Equal(t, "new", mustGet(t, c, am.Name).Annotations["keep"])
	require.NoError(t, k8sstore.RemoveLegacyCredentials(ctx, c))
	got := mustGet(t, c, am.Name)
	require.Equal(t, map[string]string{"keep": "new"}, got.Annotations)
	require.NoError(t, k8sstore.RemoveLegacyCredentials(ctx, c))
	require.Equal(t, got.ResourceVersion, mustGet(t, c, am.Name).ResourceVersion)
}
