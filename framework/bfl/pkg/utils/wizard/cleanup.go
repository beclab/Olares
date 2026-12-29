// Package wizard removes a completed tenant's setup workload independently of Auth.
package wizard

import (
	"context"
	"fmt"

	"bytetrade.io/web3os/bfl/pkg/constants"
	iam "github.com/beclab/api/iam/v1alpha2"
	apps "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Cleanup runs both after the status commit and from the User informer.
// Never repeat the password change to recover from a failed deletion.
func Cleanup(ctx context.Context, c client.Client, uid types.UID) error {
	owner := constants.Username
	ns := "user-space-" + owner
	if owner == "" || uid == "" || constants.Namespace != ns {
		return fmt.Errorf("invalid wizard tenant")
	}
	var d apps.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: "wizard"}, &d); err != nil {
		return client.IgnoreNotFound(err)
	}
	if d.DeletionTimestamp != nil {
		return nil
	}
	release := d.Annotations["meta.helm.sh/release-name"]
	// Only the initial release owns a NodePort and registered entry policies.
	// Its controller also handles recovery after the password request returns.
	if release == "wizard" {
		return nil
	}
	if d.UID == "" || d.ResourceVersion == "" || d.Labels["app"] != "wizard" || d.Annotations["meta.helm.sh/release-namespace"] != ns ||
		release != "wizard-"+owner || d.Spec.Template.Spec.ServiceAccountName != "bfl-wizard" {
		return fmt.Errorf("unexpected wizard deployment")
	}
	var u iam.User
	if err := c.Get(ctx, client.ObjectKey{Name: owner}, &u); err != nil {
		return client.IgnoreNotFound(err)
	}
	if u.UID != uid || u.DeletionTimestamp != nil || u.Annotations[constants.UserTerminusWizardStatus] != string(constants.Completed) {
		return nil
	}
	return client.IgnoreNotFound(c.Delete(ctx, &d, client.Preconditions{UID: &d.UID, ResourceVersion: &d.ResourceVersion}))
}
