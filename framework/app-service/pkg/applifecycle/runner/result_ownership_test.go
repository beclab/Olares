package runner

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/fake"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/ports"
)

type handlerCounts struct {
	mu     sync.Mutex
	counts map[string]int
}

func (c *handlerCounts) hit(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	c.counts[name]++
}

func (c *handlerCounts) get(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[name]
}

func counting(c *handlerCounts, name string, res domain.Result) domain.HandlerFunc {
	return func(context.Context, domain.World) domain.Result {
		c.hit(name)
		return res
	}
}

func toState(state appv1.ApplicationManagerState) domain.Result {
	return domain.Result{Effects: []domain.Effect{
		domain.PatchAM{Status: appv1.ApplicationManagerStatus{State: state}},
		domain.EmitEvent{Type: "Normal", Reason: string(state)},
	}}
}

func awaitQueuedResult(t *testing.T, r *Runner, name string) {
	t.Helper()
	waitForTest(t, "queued workload result", func() bool {
		_, queued := r.Pending().Peek(name)
		return queued && r.InFlight() == 0
	})
}

// Installing's workload is still running when a user operation moves
// the AM to Stopping without preempting it. Its result belongs to
// Installing; Stopping gets a Tick in its place.
func TestReconcile_DropsResultLaunchedInEarlierState(t *testing.T) {
	var c handlerCounts
	table := domain.NewTransitionTable()
	table.Add(domain.Transition{From: appv1.Installing, On: domain.TriggerOp{Op: appv1.StopOp},
		Handler: counting(&c, "installing-stop", toState(appv1.Stopping))})
	table.Add(domain.Transition{From: appv1.Stopping, On: domain.WorkloadReady{},
		Handler: counting(&c, "stopping-ready", domain.Result{})})
	table.Add(domain.Transition{From: appv1.Stopping, On: domain.Tick{},
		Handler: counting(&c, "stopping-tick", domain.Result{})})

	started, release := make(chan struct{}), make(chan struct{})
	ops := &fake.WorkloadOps{InstallFunc: func(context.Context, ports.WorkloadRequest) ports.WorkloadResult {
		close(started)
		<-release
		return ports.WorkloadResult{}
	}}
	r, store := newOutstandingTestRunner(t, table, ops)
	am := outstandingTestAM("app1", appv1.Installing)
	seedOutstandingTestAM(store, am)
	world, _, err := r.buildWorld(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.launchCallWorkload(context.Background(), world, installCall()); err != nil {
		t.Fatal(err)
	}
	<-started

	r.Pending().Deliver("app1", domain.TriggerOp{Op: appv1.StopOp})
	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("enter Stopping: %v", err)
	}
	close(release)
	awaitQueuedResult(t, r, "app1")

	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("Reconcile with Installing's result: %v", err)
	}
	if got := c.get("stopping-ready"); got != 0 {
		t.Fatalf("Stopping WorkloadReady handler ran %d times, want 0", got)
	}
	if got := c.get("stopping-tick"); got != 1 {
		t.Fatalf("Stopping Tick handler ran %d times, want 1", got)
	}
	if r.workloads.outstanding("app1") {
		t.Fatal("dropped result still holds the workload slot")
	}
}

// The result's own Reconcile writes the next state, then fails on
// the event. The retry finds the restored result and the AM already
// in the next state. The result still belongs to the state that
// launched it and must not be handed to the next one.
func TestReconcile_RestoredResultKeepsTheStateThatLaunchedIt(t *testing.T) {
	var c handlerCounts
	table := domain.NewTransitionTable()
	table.Add(domain.Transition{From: appv1.Installing, On: domain.WorkloadReady{},
		Handler: counting(&c, "installing-ready", toState(appv1.Initializing))})
	table.Add(domain.Transition{From: appv1.Initializing, On: domain.WorkloadReady{},
		Handler: counting(&c, "initializing-ready", domain.Result{})})
	table.Add(domain.Transition{From: appv1.Initializing, On: domain.Tick{},
		Handler: counting(&c, "initializing-tick", domain.Result{})})

	eventErr := errors.New("event sink down")
	failEvents := true
	recorder := &fake.EventRecorder{RecordAppEventFunc: func(context.Context, ports.AppLifecycleEvent) error {
		if failEvents {
			return eventErr
		}
		return nil
	}}
	store := fake.NewAMStore()
	r, err := New(Config{
		Engine: domain.NewEngine(table), AMStore: store, WorkloadOps: &fake.WorkloadOps{},
		Validator: &fake.InstallValidator{}, ImagePuller: fake.NewImagePuller(),
		Recorder: recorder, Clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	seedOutstandingTestAM(store, outstandingTestAM("app1", appv1.Installing))
	world, _, err := r.buildWorld(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.launchCallWorkload(context.Background(), world, installCall()); err != nil {
		t.Fatal(err)
	}
	awaitQueuedResult(t, r, "app1")

	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); !errors.Is(err, eventErr) {
		t.Fatalf("first Reconcile err = %v, want %v", err, eventErr)
	}
	if got, _ := store.Get(context.Background(), "app1"); got.Status.State != appv1.Initializing {
		t.Fatalf("state = %s, want Initializing written before the event failed", got.Status.State)
	}
	if _, queued := r.Pending().Peek("app1"); !queued {
		t.Fatal("result was not restored after the failed Reconcile")
	}

	failEvents = false
	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("retry Reconcile: %v", err)
	}
	if got := c.get("initializing-ready"); got != 0 {
		t.Fatalf("Initializing WorkloadReady handler ran %d times, want 0", got)
	}
	if got := c.get("initializing-tick"); got != 1 {
		t.Fatalf("Initializing Tick handler ran %d times, want 1", got)
	}
}

// A patch that changes no field leaves the ResourceVersion where it
// was. That version is still the latest, so reading it again must not
// count as outdated.
func TestReconcile_UnchangedWriteDoesNotBlockLaterReads(t *testing.T) {
	var c handlerCounts
	table := domain.NewTransitionTable()
	table.Add(domain.Transition{From: appv1.Running, On: domain.Tick{},
		Handler: counting(&c, "running-tick", domain.Result{Effects: []domain.Effect{
			domain.PatchAM{Status: appv1.ApplicationManagerStatus{State: appv1.Running, Message: "same"}},
		}})})
	r, store := newOutstandingTestRunner(t, table, &fake.WorkloadOps{})
	seedOutstandingTestAM(store, outstandingTestAM("app1", appv1.Running))

	for i := 0; i < 3; i++ {
		if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
			t.Fatalf("Reconcile #%d: %v", i+1, err)
		}
	}
	if got := c.get("running-tick"); got != 3 {
		t.Fatalf("Running Tick handler ran %d times, want 3", got)
	}
}

// failingPatchStore fails status writes with an error that says
// nothing about whether the write landed.
type failingPatchStore struct {
	*fake.AMStore
	fail bool
}

func (s *failingPatchStore) PatchStatus(ctx context.Context, name, rv string, patch ports.StatusPatch) (string, error) {
	if s.fail {
		return rv, errors.New("apiserver timeout")
	}
	return s.AMStore.PatchStatus(ctx, name, rv, patch)
}

// A write that failed with an unknown outcome may have landed, so the
// version it was based on counts as outdated, but only for a bounded
// time: if it did not land, that version stays the latest.
func TestReconcile_UnconfirmedWriteBlocksReadsOnlyUntilTTL(t *testing.T) {
	var c handlerCounts
	table := domain.NewTransitionTable()
	table.Add(domain.Transition{From: appv1.Running, On: domain.Tick{},
		Handler: counting(&c, "running-tick", toState(appv1.Stopping))})
	base := fake.NewAMStore()
	store := &failingPatchStore{AMStore: base, fail: true}
	clock := fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	r, err := New(Config{
		Engine: domain.NewEngine(table), AMStore: store, WorkloadOps: &fake.WorkloadOps{},
		Validator: &fake.InstallValidator{}, ImagePuller: fake.NewImagePuller(),
		Recorder: &fake.EventRecorder{}, Clock: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	seedOutstandingTestAM(base, outstandingTestAM("app1", appv1.Running))

	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err == nil {
		t.Fatal("first Reconcile succeeded, want the write error")
	}
	store.fail = false
	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("Reconcile within TTL: %v", err)
	}
	if got := c.get("running-tick"); got != 1 {
		t.Fatalf("Running Tick handler ran %d times within TTL, want 1", got)
	}

	clock.Advance(unconfirmedWriteTTL)
	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("Reconcile after TTL: %v", err)
	}
	if got := c.get("running-tick"); got != 2 {
		t.Fatalf("Running Tick handler ran %d times after TTL, want 2", got)
	}
	if got, _ := base.Get(context.Background(), "app1"); got.Status.State != appv1.Stopping {
		t.Fatalf("state = %s, want Stopping", got.Status.State)
	}
}

// notSentPatchStore fails a status write before the Patch request exists.
type notSentPatchStore struct {
	*fake.AMStore
	fail bool
}

func (s *notSentPatchStore) PatchStatus(ctx context.Context, name, rv string, patch ports.StatusPatch) (string, error) {
	if s.fail {
		return rv, &ports.WriteNotSent{Err: errors.New("live get timeout")}
	}
	return s.AMStore.PatchStatus(ctx, name, rv, patch)
}

// A read that fails before the status Patch is sent did not change the
// AM. The completed workload result stays with the state that launched
// it and is applied on retry, instead of being dropped for a Tick.
func TestReconcile_WriteNotSentKeepsTheResultForRetry(t *testing.T) {
	var c handlerCounts
	table := domain.NewTransitionTable()
	table.Add(domain.Transition{From: appv1.Installing, On: domain.WorkloadReady{},
		Handler: counting(&c, "installing-ready", toState(appv1.Initializing))})
	table.Add(domain.Transition{From: appv1.Installing, On: domain.Tick{},
		Handler: counting(&c, "installing-tick", domain.Result{})})
	table.Add(domain.Transition{From: appv1.Initializing, On: domain.WorkloadReady{},
		Handler: counting(&c, "initializing-ready", domain.Result{})})
	table.Add(domain.Transition{From: appv1.Initializing, On: domain.Tick{},
		Handler: counting(&c, "initializing-tick", domain.Result{})})

	base := fake.NewAMStore()
	store := &notSentPatchStore{AMStore: base, fail: true}
	r, err := New(Config{
		Engine: domain.NewEngine(table), AMStore: store, WorkloadOps: &fake.WorkloadOps{},
		Validator: &fake.InstallValidator{}, ImagePuller: fake.NewImagePuller(),
		Recorder: &fake.EventRecorder{}, Clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	seedOutstandingTestAM(base, outstandingTestAM("app1", appv1.Installing))
	world, _, err := r.buildWorld(context.Background(), "app1")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.launchCallWorkload(context.Background(), world, installCall()); err != nil {
		t.Fatal(err)
	}
	awaitQueuedResult(t, r, "app1")

	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err == nil {
		t.Fatal("first Reconcile succeeded, want the read error")
	}
	if got, _ := base.Get(context.Background(), "app1"); got.Status.State != appv1.Installing {
		t.Fatalf("state = %s, want Installing", got.Status.State)
	}
	if _, queued := r.Pending().Peek("app1"); !queued {
		t.Fatal("workload result was not restored")
	}

	store.fail = false
	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("retry Reconcile: %v", err)
	}
	if got := c.get("installing-ready"); got != 2 {
		t.Fatalf("Installing WorkloadReady handler ran %d times, want 2", got)
	}
	if got := c.get("installing-tick") + c.get("initializing-ready") + c.get("initializing-tick"); got != 0 {
		t.Fatalf("other handlers ran %d times, want 0", got)
	}
	if got, _ := base.Get(context.Background(), "app1"); got.Status.State != appv1.Initializing {
		t.Fatalf("state = %s, want Initializing", got.Status.State)
	}
}

// statusErrPatchStore fails a status write with one apiserver status.
type statusErrPatchStore struct {
	*fake.AMStore
	status error
}

func (s *statusErrPatchStore) PatchStatus(ctx context.Context, name, rv string, patch ports.StatusPatch) (string, error) {
	if s.status != nil {
		return rv, s.status
	}
	return s.AMStore.PatchStatus(ctx, name, rv, patch)
}

func statusFailure(code int32) error {
	return &apierrors.StatusError{ErrStatus: metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    code,
		Message: "rejected",
	}}
}

// A 4xx from the status Patch refused the write. The AM is unchanged,
// so the completed workload result still belongs to this state and is
// applied on retry.
func TestReconcile_RejectedStatusWriteKeepsTheResultForRetry(t *testing.T) {
	codes := []int32{
		http.StatusBadRequest,
		http.StatusForbidden,
		http.StatusUnprocessableEntity,
		http.StatusTooManyRequests,
	}
	for _, code := range codes {
		t.Run(http.StatusText(int(code)), func(t *testing.T) {
			var c handlerCounts
			table := domain.NewTransitionTable()
			table.Add(domain.Transition{From: appv1.Installing, On: domain.WorkloadReady{},
				Handler: counting(&c, "installing-ready", toState(appv1.Initializing))})
			table.Add(domain.Transition{From: appv1.Installing, On: domain.Tick{},
				Handler: counting(&c, "installing-tick", domain.Result{})})
			table.Add(domain.Transition{From: appv1.Initializing, On: domain.WorkloadReady{},
				Handler: counting(&c, "initializing-ready", domain.Result{})})
			table.Add(domain.Transition{From: appv1.Initializing, On: domain.Tick{},
				Handler: counting(&c, "initializing-tick", domain.Result{})})

			base := fake.NewAMStore()
			store := &statusErrPatchStore{AMStore: base, status: statusFailure(code)}
			r, err := New(Config{
				Engine: domain.NewEngine(table), AMStore: store, WorkloadOps: &fake.WorkloadOps{},
				Validator: &fake.InstallValidator{}, ImagePuller: fake.NewImagePuller(),
				Recorder: &fake.EventRecorder{}, Clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(r.Stop)
			seedOutstandingTestAM(base, outstandingTestAM("app1", appv1.Installing))
			world, _, err := r.buildWorld(context.Background(), "app1")
			if err != nil {
				t.Fatal(err)
			}
			if err := r.launchCallWorkload(context.Background(), world, installCall()); err != nil {
				t.Fatal(err)
			}
			awaitQueuedResult(t, r, "app1")

			if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err == nil {
				t.Fatal("first Reconcile succeeded, want the status error")
			}
			if got, _ := base.Get(context.Background(), "app1"); got.Status.State != appv1.Installing {
				t.Fatalf("state = %s, want Installing", got.Status.State)
			}
			if _, queued := r.Pending().Peek("app1"); !queued {
				t.Fatal("workload result was not restored")
			}

			store.status = nil
			if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
				t.Fatalf("retry Reconcile: %v", err)
			}
			if got := c.get("installing-ready"); got != 2 {
				t.Fatalf("Installing WorkloadReady handler ran %d times, want 2", got)
			}
			if got := c.get("installing-tick") + c.get("initializing-ready") + c.get("initializing-tick"); got != 0 {
				t.Fatalf("other handlers ran %d times, want 0", got)
			}
			if got, _ := base.Get(context.Background(), "app1"); got.Status.State != appv1.Initializing {
				t.Fatalf("state = %s, want Initializing", got.Status.State)
			}
		})
	}
}

// A 5xx status still has an unknown outcome: the version stays
// outdated until the unconfirmed-write TTL, and the handler does not
// run again while that holds.
func TestReconcile_ServerErrorStatusWriteStaysUnconfirmed(t *testing.T) {
	var c handlerCounts
	table := domain.NewTransitionTable()
	table.Add(domain.Transition{From: appv1.Running, On: domain.Tick{},
		Handler: counting(&c, "running-tick", toState(appv1.Stopping))})
	base := fake.NewAMStore()
	store := &statusErrPatchStore{AMStore: base, status: statusFailure(http.StatusInternalServerError)}
	clock := fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	r, err := New(Config{
		Engine: domain.NewEngine(table), AMStore: store, WorkloadOps: &fake.WorkloadOps{},
		Validator: &fake.InstallValidator{}, ImagePuller: fake.NewImagePuller(),
		Recorder: &fake.EventRecorder{}, Clock: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	seedOutstandingTestAM(base, outstandingTestAM("app1", appv1.Running))

	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err == nil {
		t.Fatal("first Reconcile succeeded, want the server error")
	}
	store.status = nil
	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("Reconcile within TTL: %v", err)
	}
	if got := c.get("running-tick"); got != 1 {
		t.Fatalf("Running Tick handler ran %d times within TTL, want 1", got)
	}

	clock.Advance(unconfirmedWriteTTL)
	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("Reconcile after TTL: %v", err)
	}
	if got := c.get("running-tick"); got != 2 {
		t.Fatalf("Running Tick handler ran %d times after TTL, want 2", got)
	}
	if got, _ := base.Get(context.Background(), "app1"); got.Status.State != appv1.Stopping {
		t.Fatalf("state = %s, want Stopping", got.Status.State)
	}
}

// staleGetStore returns one snapshot older than the store's current
// object, as an informer cache that has not seen the Runner's last
// write yet would.
type staleGetStore struct {
	*fake.AMStore
	mu    sync.Mutex
	stale *appv1.ApplicationManager
}

func (s *staleGetStore) Get(ctx context.Context, name string) (*appv1.ApplicationManager, error) {
	s.mu.Lock()
	stale := s.stale
	s.stale = nil
	s.mu.Unlock()
	if stale != nil {
		return stale.DeepCopy(), nil
	}
	return s.AMStore.Get(ctx, name)
}

// A Reconcile that reads a version this Runner already wrote past must
// not decide anything from it: no handler runs, the queue is left
// alone and the Reconcile is retried.
func TestReconcile_SkipsVersionOlderThanOwnWrite(t *testing.T) {
	var c handlerCounts
	table := domain.NewTransitionTable()
	table.Add(domain.Transition{From: appv1.Running, On: domain.TriggerOp{Op: appv1.StopOp},
		Handler: counting(&c, "running-stop", toState(appv1.Stopping))})
	table.Add(domain.Transition{From: appv1.Running, On: domain.TriggerOp{Op: appv1.UninstallOp},
		Handler: counting(&c, "running-uninstall", domain.Result{})})
	table.Add(domain.Transition{From: appv1.Running, On: domain.Tick{},
		Handler: counting(&c, "running-tick", domain.Result{})})
	table.Add(domain.Transition{From: appv1.Stopping, On: domain.TriggerOp{Op: appv1.UninstallOp},
		Handler: counting(&c, "stopping-uninstall", domain.Result{})})

	base := fake.NewAMStore()
	store := &staleGetStore{AMStore: base}
	r, err := New(Config{
		Engine: domain.NewEngine(table), AMStore: store, WorkloadOps: &fake.WorkloadOps{},
		Validator: &fake.InstallValidator{}, ImagePuller: fake.NewImagePuller(),
		Recorder: &fake.EventRecorder{}, Clock: fake.NewClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	seedOutstandingTestAM(base, outstandingTestAM("app1", appv1.Running))
	beforeStop, _ := base.Get(context.Background(), "app1")

	r.Pending().Deliver("app1", domain.TriggerOp{Op: appv1.StopOp})
	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("enter Stopping: %v", err)
	}

	r.Pending().Deliver("app1", domain.TriggerOp{Op: appv1.UninstallOp})
	store.mu.Lock()
	store.stale = beforeStop
	store.mu.Unlock()
	out, err := r.Reconcile(context.Background(), Request{Name: "app1"})
	if err != nil {
		t.Fatalf("stale Reconcile: %v", err)
	}
	if !out.Requeue && out.RequeueAfter <= 0 {
		t.Fatalf("stale outcome = %+v, want a retry", out)
	}
	if n := c.get("running-uninstall") + c.get("running-tick"); n != 0 {
		t.Fatalf("Running handlers ran %d times on a stale read, want 0", n)
	}
	if _, queued := r.Pending().Peek("app1"); !queued {
		t.Fatal("stale Reconcile consumed the queued UninstallOp")
	}

	if _, err := r.Reconcile(context.Background(), Request{Name: "app1"}); err != nil {
		t.Fatalf("fresh Reconcile: %v", err)
	}
	if got := c.get("stopping-uninstall"); got != 1 {
		t.Fatalf("Stopping UninstallOp handler ran %d times, want 1", got)
	}
}
