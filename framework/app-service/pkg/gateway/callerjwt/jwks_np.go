package callerjwt

import (
	"context"
	"fmt"
	"time"
)

// Request a fresh attestation from the only process that owns the policy.
func (r *IssuerReconciler) reconcileJWKSIngressNP(ctx context.Context) error {
	if r.checkIngress == nil {
		return fmt.Errorf("missing JWKS traffic policy observer")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return r.checkIngress(ctx)
}
