package linkerd

import (
	"context"
	"fmt"
	"time"

	coordination "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Bound each writer to a deadline shorter than the lease, including enough
// grace for an in-flight Helm hook. Never unlock a replacement lease.
func exclusive(ctx context.Context, c client.Client, fn func(context.Context) error) error {
	const limit = 15 * time.Minute
	key := client.ObjectKey{Namespace: Namespace, Name: "olares-linkerd-upgrade"}
	var lock coordination.Lease
	err := c.Get(ctx, key, &lock)
	create := apierrors.IsNotFound(err)
	if !create {
		if err != nil {
			return err
		}
		if lock.DeletionTimestamp != nil || lock.Spec.RenewTime == nil || lock.Spec.LeaseDurationSeconds == nil || lock.Labels["app.kubernetes.io/managed-by"] != "olares-cli" ||
			time.Now().Before(lock.Spec.RenewTime.Add(time.Duration(*lock.Spec.LeaseDurationSeconds)*time.Second)) {
			return fmt.Errorf("Linkerd release is locked")
		}
	}
	lock.Name, lock.Namespace = key.Name, key.Namespace
	lock.Labels = map[string]string{"app.kubernetes.io/managed-by": "olares-cli"}
	t := meta.NewMicroTime(time.Now())
	lock.Spec = coordination.LeaseSpec{HolderIdentity: ptr.To(string(uuid.NewUUID())), RenewTime: &t, LeaseDurationSeconds: ptr.To(int32((limit + 6*time.Minute) / time.Second))}
	if create {
		err = c.Create(ctx, &lock)
	} else {
		err = c.Update(ctx, &lock)
	}
	if err != nil {
		return fmt.Errorf("acquire Linkerd lease: %w", err)
	}
	bounded, cancel := context.WithDeadline(ctx, t.Add(limit))
	defer cancel()
	runErr := fn(bounded)
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	// A timed-out Helm action may still be completing its last API call.
	if bounded.Err() != nil {
		return bounded.Err()
	}
	if err := c.Delete(cleanup, &lock, client.Preconditions{UID: &lock.UID, ResourceVersion: &lock.ResourceVersion}); err != nil && runErr == nil {
		return fmt.Errorf("release Linkerd lease: %w", err)
	}
	return runErr
}
