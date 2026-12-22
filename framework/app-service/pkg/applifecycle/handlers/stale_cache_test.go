package handlers_test

import (
	"context"
	"sync"
	"testing"

	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/fake"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/handlers"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/runner"
)

// staleAMStore models the informer cache lagging behind the API
// server: the next Get returns a snapshot taken before the Runner's
// last status write, while writes still go to the up-to-date store.
type staleAMStore struct {
	*fake.AMStore

	mu    sync.Mutex
	stale *appv1.ApplicationManager
}

func (s *staleAMStore) serveStaleOnce(am *appv1.ApplicationManager) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stale = am.DeepCopy()
}

func (s *staleAMStore) Get(ctx context.Context, name string) (*appv1.ApplicationManager, error) {
	s.mu.Lock()
	stale := s.stale
	if stale != nil && stale.Name == name {
		s.stale = nil
	}
	s.mu.Unlock()
	if stale != nil && stale.Name == name {
		return stale.DeepCopy(), nil
	}
	return s.AMStore.Get(ctx, name)
}

func newStaleCacheHarness(t *testing.T) (*e2eHarness, *staleAMStore) {
	t.Helper()
	h := newE2EHarness(t)
	store := &staleAMStore{AMStore: h.amStore}
	h.runner.Stop()
	r, err := runner.New(runner.Config{
		Engine: h.engine, AMStore: store, WorkloadOps: h.workloadOps,
		Validator: h.validator, ImagePuller: h.imagePuller,
		Recorder: h.recorder, Clock: h.clock, Requeuer: h.requeuer,
	})
	if err != nil {
		t.Fatalf("runner.New: %v", err)
	}
	h.runner = r
	t.Cleanup(r.Stop)
	return h, store
}

// stopToStopped drives Running -> Stopping -> Stopped and returns the
// AM as it was read right before the write that entered Stopped.
func stopToStopped(t *testing.T, h *e2eHarness, req runner.Request) *appv1.ApplicationManager {
	t.Helper()
	ctx := context.Background()
	h.seedRunning(req.Name, appv1.App, true)

	h.runner.Pending().Deliver(req.Name, domain.TriggerOp{Op: appv1.StopOp})
	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("enter Stopping: %v", err)
	}
	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("dispatch stop: %v", err)
	}
	awaitDispatchers(t, h)
	beforeStopped, err := h.amStore.Get(ctx, req.Name)
	if err != nil {
		t.Fatal(err)
	}
	if beforeStopped.Status.Payload[handlers.PayloadStoppingPhase] != handlers.PhaseStoppingScale {
		t.Fatalf("payload = %#v, want stopping phase scale", beforeStopped.Status.Payload)
	}
	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("consume stop result: %v", err)
	}
	assertState(t, h, req.Name, appv1.Stopped)
	return beforeStopped
}

// The incident: a Reconcile queued right after Stopping -> Stopped
// read Stopping with phase=scale from the cache, took it for a
// restart and ran Scale(0) again. A resume arriving next consumed
// that stop's result as its own scale-up and the app sat in
// Initializing with zero replicas.
func TestStopping_StaleReadAfterStoppedDoesNotStopAgain(t *testing.T) {
	ctx := context.Background()
	h, store := newStaleCacheHarness(t)
	req := runner.Request{Name: "myapp"}
	beforeStopped := stopToStopped(t, h, req)

	store.serveStaleOnce(beforeStopped)
	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("stale Reconcile: %v", err)
	}
	awaitDispatchers(t, h)
	if calls := h.workloadOps.Calls(); !sameMethods(calls, "Stop") {
		t.Fatalf("workload calls after stale read = %v, want a single Stop", workloadMethods(calls))
	}
	assertState(t, h, req.Name, appv1.Stopped)

	h.runner.Pending().Deliver(req.Name, domain.TriggerOp{Op: appv1.ResumeOp})
	reconcileUntil(t, h, req, appv1.Initializing)
	if calls := h.workloadOps.Calls(); !sameMethods(calls, "Stop", "Resume") {
		t.Fatalf("workload calls = %v, want [Stop Resume]", workloadMethods(calls))
	}
}

// A user operation popped against a stale snapshot is judged by the
// state the AM already left: Resume is not allowed in Stopping and
// would be dropped. A stale read must leave the queue alone.
func TestStaleRead_KeepsQueuedUserOperation(t *testing.T) {
	ctx := context.Background()
	h, store := newStaleCacheHarness(t)
	req := runner.Request{Name: "myapp"}
	beforeStopped := stopToStopped(t, h, req)

	h.runner.Pending().Deliver(req.Name, domain.TriggerOp{Op: appv1.ResumeOp})
	store.serveStaleOnce(beforeStopped)
	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("stale Reconcile: %v", err)
	}
	action, queued := h.runner.Pending().Peek(req.Name)
	if !queued {
		t.Fatal("queued ResumeOp was consumed by the stale Reconcile")
	}
	if op, ok := action.(domain.TriggerOp); !ok || op.Op != appv1.ResumeOp {
		t.Fatalf("queued action = %#v, want TriggerOp{ResumeOp}", action)
	}

	reconcileUntil(t, h, req, appv1.Initializing)
	if calls := h.workloadOps.Calls(); !sameMethods(calls, "Stop", "Resume") {
		t.Fatalf("workload calls = %v, want [Stop Resume]", workloadMethods(calls))
	}
}
