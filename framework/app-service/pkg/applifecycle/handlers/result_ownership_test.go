package handlers_test

import (
	"context"
	"testing"

	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/fake"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/ports"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/runner"
)

func workloadMethods(calls []fake.WorkloadCall) []string {
	out := make([]string, len(calls))
	for i, c := range calls {
		out[i] = c.Method
	}
	return out
}

func sameMethods(got []fake.WorkloadCall, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i].Method != want[i] {
			return false
		}
	}
	return true
}

// reconcileUntil drives Reconcile until the AM settles in want with no
// queued action and no workload in flight. Any Reconcile error fails
// the test: a result the current state cannot take must not loop.
func reconcileUntil(t *testing.T, h *e2eHarness, req runner.Request, want appv1.ApplicationManagerState) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		if _, err := h.runner.Reconcile(ctx, req); err != nil {
			t.Fatalf("Reconcile #%d: %v", i+1, err)
		}
		awaitDispatchers(t, h)
		got, err := h.amStore.Get(ctx, req.Name)
		if err != nil {
			t.Fatal(err)
		}
		_, queued := h.runner.Pending().Peek(req.Name)
		if got.Status.State == want && !queued && h.runner.InFlight() == 0 {
			return
		}
	}
	got, _ := h.amStore.Get(ctx, req.Name)
	t.Fatalf("state = %s after 10 Reconciles, want %s; workload calls = %v",
		got.Status.State, want, workloadMethods(h.workloadOps.Calls()))
}

func requestStop(t *testing.T, h *e2eHarness, name string, durable bool) {
	t.Helper()
	if !durable {
		h.runner.Pending().Deliver(name, domain.TriggerOp{Op: appv1.StopOp})
		return
	}
	ctx := context.Background()
	am, err := h.amStore.Get(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.amStore.PatchSpecAndAnnotations(ctx, name, am.ResourceVersion,
		&ports.SpecPatch{OpType: appv1.StopOp},
		&ports.AnnotationPatch{Set: map[string]string{domain.AnnotationOperationRequestID: "stop-1"}},
	); err != nil {
		t.Fatal(err)
	}
}

func assertState(t *testing.T, h *e2eHarness, name string, want appv1.ApplicationManagerState) {
	t.Helper()
	got, err := h.amStore.Get(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status.State != want {
		t.Fatalf("state = %s, want %s", got.Status.State, want)
	}
}

// Stop is accepted while Resuming's Scale(-1) runs. Entering Stopping
// does not dispatch Stop; the next Tick does. When the scale-up returns
// in between, its result reaches Stopping before Stopping has started
// anything, and must not be taken as the stop finishing or as an
// error. Stopping has to run its own Stop.
func TestResuming_StopWhileScaleUpRunsReachesStopped(t *testing.T) {
	for _, tc := range []struct {
		name    string
		durable bool
	}{
		{"queued stop", false},
		{"durable stop request", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			h := newE2EHarness(t)
			req := runner.Request{Name: "myapp"}
			h.seedResuming(req.Name)
			started, release, fn := parkedWorkload()
			h.workloadOps.ResumeFunc = fn

			if _, err := h.runner.Reconcile(ctx, req); err != nil {
				t.Fatalf("start resume: %v", err)
			}
			awaitChan(t, started, "resume workload")

			requestStop(t, h, req.Name, tc.durable)
			if _, err := h.runner.Reconcile(ctx, req); err != nil {
				t.Fatalf("enter Stopping: %v", err)
			}
			assertState(t, h, req.Name, appv1.Stopping)

			release()
			awaitDispatchers(t, h)
			reconcileUntil(t, h, req, appv1.Stopped)
			if calls := h.workloadOps.Calls(); !sameMethods(calls, "Resume", "Stop") {
				t.Fatalf("workload calls = %v, want [Resume Stop]", workloadMethods(calls))
			}
		})
	}
}

// Same window as Resuming: ApplyingEnv accepts StopOp while its helm
// upgrade runs.
func TestApplyingEnv_StopWhileApplyEnvRunsReachesStopped(t *testing.T) {
	ctx := context.Background()
	h := newE2EHarness(t)
	req := runner.Request{Name: "myapp"}
	h.seedApplyingEnv(req.Name)
	started, release, fn := parkedWorkload()
	h.workloadOps.ApplyEnvFunc = fn

	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("start apply env: %v", err)
	}
	awaitChan(t, started, "apply env workload")

	requestStop(t, h, req.Name, false)
	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("enter Stopping: %v", err)
	}
	assertState(t, h, req.Name, appv1.Stopping)

	release()
	awaitDispatchers(t, h)
	reconcileUntil(t, h, req, appv1.Stopped)
	if calls := h.workloadOps.Calls(); !sameMethods(calls, "ApplyEnv", "Stop") {
		t.Fatalf("workload calls = %v, want [ApplyEnv Stop]", workloadMethods(calls))
	}
}

// InitializingCanceling hands off to Stopping without waiting for
// WaitLaunch. A launch wait that returns before Stopping's first Tick
// must not be taken as Stopping's result.
func TestInitializingCancel_WaitLaunchReturnsBeforeStopReachesStopped(t *testing.T) {
	ctx := context.Background()
	h := newE2EHarness(t)
	req := runner.Request{Name: "myapp"}
	h.seedInitializing(req.Name, appv1.InstallOp)
	started, release, fn := parkedWorkload()
	h.workloadOps.WaitForLaunchFunc = fn

	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("start launch wait: %v", err)
	}
	awaitChan(t, started, "launch wait workload")

	h.runner.Pending().Deliver(req.Name, domain.TriggerOp{Op: appv1.CancelOp})
	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("enter InitializingCanceling: %v", err)
	}
	assertState(t, h, req.Name, appv1.InitializingCanceling)
	if _, err := h.runner.Reconcile(ctx, req); err != nil {
		t.Fatalf("hand off to Stopping: %v", err)
	}
	assertState(t, h, req.Name, appv1.Stopping)

	release()
	awaitDispatchers(t, h)
	reconcileUntil(t, h, req, appv1.Stopped)
	if calls := h.workloadOps.Calls(); !sameMethods(calls, "WaitForLaunch", "Stop") {
		t.Fatalf("workload calls = %v, want [WaitForLaunch Stop]", workloadMethods(calls))
	}
}
