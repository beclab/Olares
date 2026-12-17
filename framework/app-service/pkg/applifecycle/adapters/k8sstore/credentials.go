package k8sstore

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// RemoveLegacyCredentials runs before the workers start. Use an uncached
// client so a retry sees the last completed page. Never replace a newer
// operation, log its data or replay a credential from a previous install.
func RemoveLegacyCredentials(ctx context.Context, c client.Client) error {
	var cursor string
	for {
		var list appv1.ApplicationManagerList
		if err := c.List(ctx, &list, client.Limit(100), client.Continue(cursor)); err != nil {
			return fmt.Errorf("cannot list application managers during credential cleanup")
		}
		for i := range list.Items {
			am := &list.Items[i]
			if _, found := am.Annotations[api.AppTokenKey]; !found {
				continue
			}
			old := am.DeepCopy()
			delete(am.Annotations, api.AppTokenKey)
			if err := c.Patch(ctx, am, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{})); err != nil && !apierrors.IsNotFound(err) {
				return fmt.Errorf("credential cleanup interrupted for application manager %s", am.Name)
			}
		}
		cursor = list.Continue
		if cursor == "" {
			return nil
		}
	}
}
