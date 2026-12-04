package callerjwt

import (
	"context"
	"fmt"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	netv1 "k8s.io/api/networking/v1"
	equality "k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The issuer publishes trust only after the transport controller has installed
// the dedicated gateway grant for the JWKS listener.
func (r *IssuerReconciler) reconcileJWKSIngressNP(ctx context.Context) error {
	desired := catalog.JWKSIngress()
	var live netv1.NetworkPolicy
	if err := r.Client.Get(ctx, client.ObjectKeyFromObject(desired), &live); err != nil {
		return err
	}
	if live.DeletionTimestamp != nil || live.Labels[catalog.OwnerLabel] != catalog.Owner || !equality.Semantic.DeepEqual(live.Spec, desired.Spec) {
		return fmt.Errorf("waiting for verified JWKS ingress policy in %s", desired.Namespace)
	}
	return nil
}
