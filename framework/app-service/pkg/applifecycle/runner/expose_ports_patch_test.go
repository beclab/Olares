package runner

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/fake"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/ports"
)

func TestPatchExposeConfig_UsesLatestResourceVersion(t *testing.T) {
	store := fake.NewAMStore()
	store.Add(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "app1"},
		Spec:       appv1.ApplicationManagerSpec{Config: `{"old":true}`},
	})
	snap, err := store.Get(context.Background(), "app1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if _, err := store.PatchStatus(context.Background(), "app1", snap.ResourceVersion, ports.StatusPatch{
		State:  appv1.Installing,
		Reason: "ExposePortsStarted",
	}); err != nil {
		t.Fatalf("PatchStatus: %v", err)
	}

	r := &Runner{amStore: store}
	if err := r.patchExposeConfig(context.Background(), "app1", []byte(`{"ports":1}`)); err != nil {
		t.Fatalf("patchExposeConfig: %v", err)
	}
	got, err := store.Get(context.Background(), "app1")
	if err != nil {
		t.Fatalf("Get after patch: %v", err)
	}
	if got.Spec.Config != `{"ports":1}` {
		t.Fatalf("Spec.Config = %q, want assigned ports", got.Spec.Config)
	}
	if got.Status.State != appv1.Installing {
		t.Fatalf("Status.State = %q, want Installing", got.Status.State)
	}
}

// liveGetStore's Get stays on the snapshot from before the status
// write. GetLive returns the store's current object. A spec patch
// that uses the cache version conflicts with the phase stamp.
type liveGetStore struct {
	*fake.AMStore
	stale      *appv1.ApplicationManager
	liveErr    error
	liveFails  int
	liveCalls  int
	patchErr   error
	patchFails int
	patchCalls int
}

func (s *liveGetStore) Get(ctx context.Context, name string) (*appv1.ApplicationManager, error) {
	if s.stale != nil && s.stale.Name == name {
		return s.stale.DeepCopy(), nil
	}
	return s.AMStore.Get(ctx, name)
}

func (s *liveGetStore) GetLive(ctx context.Context, name string) (*appv1.ApplicationManager, error) {
	s.liveCalls++
	if s.liveFails > 0 {
		s.liveFails--
		return nil, s.liveErr
	}
	return s.AMStore.Get(ctx, name)
}

func (s *liveGetStore) PatchSpecAndAnnotations(ctx context.Context, name, rv string, spec *ports.SpecPatch, ann *ports.AnnotationPatch) (string, error) {
	s.patchCalls++
	if s.patchFails > 0 {
		s.patchFails--
		return rv, s.patchErr
	}
	return s.AMStore.PatchSpecAndAnnotations(ctx, name, rv, spec, ann)
}

func TestPatchExposeConfig_UsesLiveResourceVersionWhenCacheLags(t *testing.T) {
	base := fake.NewAMStore()
	base.Add(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "app1"},
		Spec:       appv1.ApplicationManagerSpec{Config: `{"old":true}`},
	})
	stale, err := base.Get(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := base.PatchStatus(context.Background(), "app1", stale.ResourceVersion, ports.StatusPatch{
		State:  appv1.Installing,
		Reason: "ExposePortsStarted",
	}); err != nil {
		t.Fatal(err)
	}
	live, err := base.Get(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}

	store := &liveGetStore{AMStore: base, stale: stale}
	r := &Runner{amStore: store, clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))}
	if err := r.patchExposeConfig(context.Background(), "app1", []byte(`{"ports":1}`)); err != nil {
		t.Fatalf("patchExposeConfig: %v", err)
	}
	got, err := base.Get(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.Config != `{"ports":1}` {
		t.Fatalf("Spec.Config = %q, want assigned ports", got.Spec.Config)
	}
	if got.Status.State != appv1.Installing {
		t.Fatalf("Status.State = %q, want Installing", got.Status.State)
	}
	if store.liveCalls == 0 {
		t.Fatal("patchExposeConfig did not read the live AM")
	}
	if !r.written.outdated("app1", stale.ResourceVersion, r.clock.Now()) {
		t.Fatal("stale cache version was accepted after the live write")
	}
	if !r.written.outdated("app1", stale.ResourceVersion, r.clock.Now()) {
		t.Fatal("second read cleared the live write")
	}
	if !r.written.outdated("app1", live.ResourceVersion, r.clock.Now().Add(unconfirmedWriteTTL)) {
		t.Fatal("live version was not kept as a confirmed write")
	}
}

func TestPatchExposeConfig_RetriesTransientLiveRead(t *testing.T) {
	base := fake.NewAMStore()
	base.Add(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "app1"},
		Spec:       appv1.ApplicationManagerSpec{Config: `{"old":true}`},
	})
	store := &liveGetStore{AMStore: base, liveErr: context.DeadlineExceeded, liveFails: 2}
	r := &Runner{amStore: store, clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))}
	if err := r.patchExposeConfig(context.Background(), "app1", []byte(`{"ports":1}`)); err != nil {
		t.Fatalf("patchExposeConfig: %v", err)
	}
	if store.liveCalls != 3 {
		t.Fatalf("GetLive calls = %d, want 3", store.liveCalls)
	}
	if store.patchCalls != 1 {
		t.Fatalf("Patch calls = %d, want 1", store.patchCalls)
	}
	got, err := base.Get(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.Config != `{"ports":1}` {
		t.Fatalf("Spec.Config = %q, want assigned ports", got.Spec.Config)
	}
}

func TestPatchExposeConfig_DoesNotRetryPatchTimeout(t *testing.T) {
	base := fake.NewAMStore()
	base.Add(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "app1"},
		Spec:       appv1.ApplicationManagerSpec{Config: `{"old":true}`},
	})
	snap, err := base.Get(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	store := &liveGetStore{AMStore: base, patchErr: context.DeadlineExceeded, patchFails: 1}
	r := &Runner{amStore: store, clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))}
	err = r.patchExposeConfig(context.Background(), "app1", []byte(`{"ports":1}`))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("patchExposeConfig = %v, want deadline exceeded", err)
	}
	if store.patchCalls != 1 {
		t.Fatalf("Patch calls = %d, want 1", store.patchCalls)
	}
	if !r.written.outdated("app1", snap.ResourceVersion, r.clock.Now()) {
		t.Fatal("patch timeout was not recorded as an unconfirmed write")
	}
	got, err := base.Get(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.Config != `{"old":true}` {
		t.Fatalf("Spec.Config = %q, want the patch not to land in the store", got.Spec.Config)
	}
}

func TestPatchExposeConfig_RetriesWriteNotSentLiveRead(t *testing.T) {
	base := fake.NewAMStore()
	base.Add(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "app1"},
		Spec:       appv1.ApplicationManagerSpec{Config: `{"old":true}`},
	})
	store := &liveGetStore{
		AMStore:    base,
		patchErr:   &ports.WriteNotSent{Err: context.DeadlineExceeded},
		patchFails: 2,
	}
	r := &Runner{amStore: store, clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))}
	if err := r.patchExposeConfig(context.Background(), "app1", []byte(`{"ports":1}`)); err != nil {
		t.Fatalf("patchExposeConfig: %v", err)
	}
	if store.patchCalls != 3 {
		t.Fatalf("Patch calls = %d, want 3", store.patchCalls)
	}
	got, err := base.Get(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.Config != `{"ports":1}` {
		t.Fatalf("Spec.Config = %q, want assigned ports", got.Spec.Config)
	}
}

func TestPatchExposeConfig_DoesNotRetryWriteNotSentRejection(t *testing.T) {
	base := fake.NewAMStore()
	base.Add(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "app1"},
		Spec:       appv1.ApplicationManagerSpec{Config: `{"old":true}`},
	})
	snap, err := base.Get(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	store := &liveGetStore{
		AMStore:    base,
		patchErr:   &ports.WriteNotSent{Err: errors.New("rejected")},
		patchFails: 1,
	}
	r := &Runner{amStore: store, clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))}
	err = r.patchExposeConfig(context.Background(), "app1", []byte(`{"ports":1}`))
	var notSent *ports.WriteNotSent
	if !errors.As(err, &notSent) {
		t.Fatalf("patchExposeConfig = %v, want WriteNotSent", err)
	}
	if store.patchCalls != 1 {
		t.Fatalf("Patch calls = %d, want 1", store.patchCalls)
	}
	if r.written.outdated("app1", snap.ResourceVersion, r.clock.Now()) {
		t.Fatal("a read that failed before the Patch was sent was recorded as an unconfirmed write")
	}
}

func TestRetryableLiveRead(t *testing.T) {
	reset := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	unavailable := apierrors.NewServiceUnavailable("unavailable")
	internal := apierrors.NewInternalError(errors.New("boom"))
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"deadline", context.DeadlineExceeded, true},
		{"reset", reset, true},
		{"unavailable", unavailable, true},
		{"internal", internal, true},
		{"canceled", context.Canceled, false},
		{"not found", apierrors.NewNotFound(appv1.GroupVersion.WithResource("applicationmanagers").GroupResource(), "app1"), false},
		{"plain", errors.New("rejected"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := retryableLiveRead(tc.err); got != tc.want {
				t.Fatalf("retryableLiveRead = %v, want %v", got, tc.want)
			}
		})
	}
}
