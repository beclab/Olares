package userspace

import (
	"context"
	"errors"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
)

var ErrTenantActivationPending = errors.New("tenant activation is still pending")

func (c *Creator) waitForAppServiceAppList(ctx context.Context) error {
	return c.waitPolicy(ctx, "app-list")
}
func (c *Creator) waitForActivationMesh(ctx context.Context) error {
	return c.waitPolicy(ctx, "tenant-workloads")
}

func (c *Creator) waitPolicy(ctx context.Context, check string) error {
	if err := observation.WaitTenant(ctx, c.k8sConfig, check, "user-space-"+c.user); err != nil {
		return fmt.Errorf("%w: %w", ErrTenantActivationPending, err)
	}
	return nil
}
