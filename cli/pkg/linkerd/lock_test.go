package linkerd

import (
	"errors"
	"strings"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	coordination "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Model durable storage: mutating the in-memory release must not complete
// the pending revision if Helm loses the last status update.
type loseCommit struct{ driver.Driver }

func (d loseCommit) Create(key string, r *release.Release) error {
	record, info := *r, *r.Info
	record.Info = &info
	return d.Driver.Create(key, &record)
}

func (d loseCommit) Update(key string, r *release.Release) error {
	if r.Info.Status == release.StatusDeployed {
		return errors.New("lost final status write")
	}
	return d.Driver.Update(key, r)
}

func TestResumeOwnedPending(t *testing.T) {
	for _, name := range []string{Name, framework} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			k := setup(t)
			k.legacy(t)
			store := k.mesh.Releases
			if name == framework {
				store = k.framework.Releases
			}
			original := store.Driver
			store.Driver = loseCommit{original}
			session, err := k.upgrade(ctx)
			if name == framework {
				must(t, err)
				err = session.WithFramework(ctx, k.detach)
			}
			if err == nil {
				t.Fatal("lost commit reported success")
			}
			store.Driver = original
			last, err := store.Last(name)
			must(t, err)
			if !last.Info.Status.IsPending() {
				t.Fatalf("want pending revision, got %s", last.Info.Status)
			}
			if _, err := k.upgrade(ctx); err == nil || !strings.Contains(err.Error(), "locked") {
				t.Fatalf("active writer displaced: %v", err)
			}
			var lease coordination.Lease
			must(t, k.c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "olares-linkerd-upgrade"}, &lease))
			then := metav1.NewMicroTime(time.Now().Add(-time.Hour))
			lease.Spec.RenewTime = &then
			must(t, k.c.Update(ctx, &lease))
			s, err := k.upgrade(ctx)
			must(t, err)
			must(t, s.WithFramework(ctx, k.detach))
			must(t, s.pins.verify(ctx, k.c, false))
			now, err := store.Last(name)
			must(t, err)
			if now.Version <= last.Version || now.Info.Status != release.StatusDeployed || k.jobs != 2 || k.deletes != 0 {
				t.Fatal("unsafe recovery")
			}
			assertPublicBundles(t, k)
		})
	}
}

func TestResumeAfterPartialCleanup(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	k.legacy(t)
	s, err := k.upgrade(ctx)
	must(t, err)
	must(t, k.detach(ctx, k.framework))
	o, err := s.pins.read(ctx, k.c, "Service/os-mesh/linkerd-dst")
	must(t, err)
	must(t, patchOwner(ctx, k.c, o, true))
	next, err := k.upgrade(ctx)
	must(t, err)
	must(t, next.WithFramework(ctx, k.detach))
	for key, prior := range s.pins.Objects {
		live, err := s.pins.read(ctx, k.c, key)
		must(t, err)
		if identify(live) != prior {
			t.Fatalf("stale keep or replaced resource %s", key)
		}
	}
	if cp, _, err := loadCheckpoint(ctx, k.c); err != nil || cp != nil {
		t.Fatal("stale checkpoint")
	}
}
