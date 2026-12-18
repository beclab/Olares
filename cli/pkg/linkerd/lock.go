package linkerd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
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
	lease := &writer{uid: string(lock.UID), resumed: !create}
	runErr := fn(context.WithValue(bounded, writerKey{}, lease))
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	// A timed-out Helm action may still be completing its last API call.
	if bounded.Err() != nil {
		return bounded.Err()
	}
	if runErr != nil {
		// Preserve the lease UID if the storage driver lost the final status write.
		for name, cfg := range lease.releases {
			last, err := cfg.Releases.Last(name)
			if errors.Is(err, driver.ErrReleaseNotFound) {
				continue
			}
			if err != nil || last.Info == nil || last.Info.Status.IsPending() && last.Info.Description == lease.marker(last) {
				return runErr
			}
		}
	}
	if err := c.Delete(cleanup, &lock, client.Preconditions{UID: &lock.UID, ResourceVersion: &lock.ResourceVersion}); err != nil && runErr == nil {
		return fmt.Errorf("release Linkerd lease: %w", err)
	}
	return runErr
}

// Only a writer that took over the same expired Lease may close an
// interrupted Helm operation. An unrelated pending release blocks migration.
const interrupted = "Previous Olares writer expired"

type writerKey struct{}
type writer struct {
	uid      string
	resumed  bool
	releases map[string]*action.Configuration
}

func (w *writer) marker(r *release.Release) string {
	return fmt.Sprintf("olares-linkerd/%s/%s/%d", w.uid, r.Name, r.Version)
}

type trackedDriver struct {
	driver.Driver
	writer *writer
}

func (d trackedDriver) Create(key string, r *release.Release) error {
	if r.Info.Status == release.StatusPendingInstall || r.Info.Status == release.StatusPendingUpgrade {
		r.Info.Description = d.writer.marker(r)
	}
	return d.Driver.Create(key, r)
}

func tracked(ctx context.Context, cfg *action.Configuration, name, namespace, chart string) (*action.Configuration, error) {
	w := ctx.Value(writerKey{}).(*writer)
	if w.releases == nil {
		w.releases = make(map[string]*action.Configuration)
	}
	w.releases[name] = cfg
	if w.resumed {
		r, err := cfg.Releases.Last(name)
		if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
			return nil, err
		}
		if err == nil && r.Info != nil && (r.Info.Status == release.StatusPendingUpgrade || r.Info.Status == release.StatusPendingInstall) &&
			w.uid != "" && r.Info.Description == w.marker(r) && r.Name == name && r.Namespace == namespace && r.Chart != nil && r.Chart.Metadata != nil && r.Chart.Name() == chart {
			r.SetStatus(release.StatusFailed, interrupted)
			if err := cfg.Releases.Update(r); err != nil {
				return nil, err
			}
		}
	}
	copy, store := *cfg, *cfg.Releases
	store.Driver = trackedDriver{store.Driver, w}
	copy.Releases = &store
	return &copy, nil
}
