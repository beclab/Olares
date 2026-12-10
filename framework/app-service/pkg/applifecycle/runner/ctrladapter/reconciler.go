package ctrladapter

import (
	"context"
	"errors"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/ctrlrequeue"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/runner"
)

// controllerName is the Named() value passed to the builder.
// Distinct from the legacy "application-manager-controller" so
// metrics + logs unambiguously identify which reconciler is
// touching an AM during the shadow-mode window when both run.
const controllerName = "app-lifecycle-runner"

// Reconciler is the reconcile.Reconciler shell around a
// *runner.Runner. Reconciler holds NO state of its own — every
// per-AM decision goes through Runner.Reconcile, so this type is
// purely a signature adapter.
type Reconciler struct {
	// Runner is the state-machine Runner. Required; a nil Runner
	// makes Reconcile return an error rather than panicking so
	// controller-runtime's error backoff surfaces the
	// misconfiguration in logs instead of the process dying.
	Runner *runner.Runner
}

// Reconcile implements reconcile.Reconciler. It delegates to
// Runner.Reconcile and maps the returned ReconcileOutcome onto a
// reconcile.Result:
//
//   - outcome.RequeueAfter  → Result.RequeueAfter (used by every
//     ScheduleTick effect the state machine emits).
//   - outcome.Requeue       → Result.Requeue (set on
//     optimistic-concurrency conflicts; the workqueue's
//     rate-limiter provides backoff on repeated conflicts, which
//     is exactly the safety net we want here — a Millisecond-
//     valued RequeueAfter would bypass that rate-limiting).
//
// The Result.Requeue field is deprecated in newer controller-
// runtime releases in favour of RequeueAfter, but it is the ONLY
// documented way to trigger a rate-limited immediate requeue and
// remains supported in v0.22.x; we accept the deprecation warning
// on that one field until upstream provides a replacement.
//
// Namespace is intentionally ignored: ApplicationManager is
// cluster-scoped, so req.Namespace is always "" and
// runner.Request only carries a name.
func (r *Reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	if r.Runner == nil {
		return reconcile.Result{}, errors.New("ctrladapter.Reconciler: Runner is nil")
	}
	outcome, err := r.Runner.Reconcile(ctx, runner.Request{Name: req.Name})
	if err != nil {
		return reconcile.Result{}, err
	}
	return outcomeToResult(outcome), nil
}

// outcomeToResult is the pure mapping ReconcileOutcome →
// reconcile.Result. Extracted from Reconciler.Reconcile so the
// mapping can be unit-tested as a table without spinning up a
// Runner + fake ports.
//
// Split rationale: everything the Reconciler adds ON TOP of the
// Runner is contained in this one function. If the mapping ever
// grows a wrinkle (e.g. deriving Requeue from a specific
// RequeueAfter sentinel), the change lives here and stays covered
// by outcomeToResult tests alone.
func outcomeToResult(o runner.ReconcileOutcome) reconcile.Result {
	return reconcile.Result{
		Requeue:      o.Requeue,
		RequeueAfter: o.RequeueAfter,
	}
}

// Setup wires a Reconciler into the given controller-runtime
// Manager. The registered controller watches THREE sources:
//
//   - For(&ApplicationManager{}) — informer-driven events (Create /
//     Update / Delete on any AM in the cluster).
//   - WatchesRawSource(requeuer.Source()) — synthetic events from
//     the Runner's CallWorkload callbacks. Those deliver an Action
//     into the in-memory queue and then Requeue, because the
//     ApplicationManager has not changed yet and the informer
//     will not enqueue.
//   - Watches(&Application{}) on Delete only — the paired AM, which
//     has the same name. Running's Tick self-heals into Uninstalling
//     when the Application is gone, but nothing else enqueues the AM
//     when the Application is removed out of band (helm uninstall,
//     namespace purge), so without this watch the AM stayed Running
//     until the next informer resync.
//
// The `requeuer` argument MUST be the same instance passed to
// runner.Config.Requeuer. Any drift means a completed workload
// result sits in a queue nothing is reading. See ctrlrequeue.doc.go.
//
// Setup returns an error on nil Runner / nil Requeuer instead of
// panicking so the caller (main.go) can bail out through the
// existing setupLog + os.Exit(1) path uniformly with every other
// controller registration.
func Setup(mgr ctrl.Manager, r *runner.Runner, requeuer *ctrlrequeue.Requeuer) error {
	if mgr == nil {
		return errors.New("ctrladapter.Setup: manager is nil")
	}
	if r == nil {
		return errors.New("ctrladapter.Setup: runner is nil")
	}
	if requeuer == nil {
		return errors.New("ctrladapter.Setup: requeuer is nil")
	}
	return ctrl.NewControllerManagedBy(mgr).
		Named(controllerName).
		For(&appv1alpha1.ApplicationManager{}).
		WatchesRawSource(requeuer.Source()).
		Watches(&appv1alpha1.Application{},
			handler.EnqueueRequestsFromMapFunc(applicationToAM),
			builder.WithPredicates(applicationDeleted)).
		Complete(&Reconciler{Runner: r})
}

// applicationToAM maps an Application to its ApplicationManager.
// Both are named {namespace}-{app} (AppResourceName and
// FmtAppMgrName), and Runner.buildWorld looks the Application up by
// the AM name, so the mapping is the identity on the name.
func applicationToAM(_ context.Context, o client.Object) []reconcile.Request {
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: o.GetName()}}}
}

// applicationDeleted passes only Application deletions. Creates and
// updates are driven by the AM itself; the runner never needs them.
var applicationDeleted = predicate.Funcs{
	CreateFunc:  func(event.CreateEvent) bool { return false },
	UpdateFunc:  func(event.UpdateEvent) bool { return false },
	DeleteFunc:  func(event.DeleteEvent) bool { return true },
	GenericFunc: func(event.GenericEvent) bool { return false },
}
