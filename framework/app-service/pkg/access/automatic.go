package access

import (
	"context"
	"fmt"
	"reflect"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const ApprovalModeKey = Group + "/approval-mode"

// Automatic decisions require an explicit AppInstance match for every
// capability. Older catalogs without restrictions remain available for
// manual review. No request field can switch the approval mode.
func (app Application) automatic(approver types.UID, now time.Time) (map[string]any, error) {
	req := app.Request
	if approver == "" || now.IsZero() || !Current(req, "AppAccessRequest") {
		return nil, fmt.Errorf("invalid approval identity")
	}
	if _, ok, _ := unstructured.NestedFieldNoCopy(req.Object, "status", "decision"); ok {
		return nil, nil
	}
	if _, ok, _ := unstructured.NestedFieldNoCopy(req.Object, "status", "issuance"); ok {
		return nil, nil
	}
	expiry, err := time.Parse(time.RFC3339, stringAt(req, "spec", "expiresAt"))
	if err != nil || !now.Before(expiry) {
		return nil, nil
	}
	digest, err := app.Scope()
	if err != nil {
		return nil, err
	}
	defs, err := capabilityIndex(app.Set)
	if err != nil {
		return nil, err
	}
	names, _, _ := unstructured.NestedStringSlice(req.Object, "spec", "capabilities")
	for _, name := range names {
		if len(defs[name].sources) == 0 {
			return nil, nil
		}
	}
	return map[string]any{"outcome": "Approved", "approverUID": string(approver), "scopeDigest": fmt.Sprintf("%x", digest), "receiptRef": "auto-" + string(req.GetUID())}, nil
}

func (a Authority) liveApplication(ctx context.Context, r Registry, req *unstructured.Unstructured) (Application, error) {
	app, err := a.application(ctx, r, req)
	if err != nil {
		return Application{}, err
	}
	for _, i := range []Instance{app.Source, app.Target.Instance} {
		ns, err := r.Client.CoreV1().Namespaces().Get(ctx, i.Namespace, metav1.GetOptions{})
		if err != nil {
			return Application{}, err
		}
		if ns.UID != i.NamespaceUID || ns.DeletionTimestamp != nil {
			return Application{}, fmt.Errorf("stale namespace binding")
		}
		owner := ns.Labels["bytetrade.io/ns-owner"]
		if i.Namespace == app.Source.Namespace && i.Owner != "platform" && owner != app.Source.Owner || owner != "" && owner != app.Source.Owner {
			return Application{}, fmt.Errorf("source and target tenant mismatch")
		}
	}
	live, err := r.Receiver(ctx, app.Set, app.Target.NamespaceUID)
	if err != nil || !reflect.DeepEqual(live, app.Target) {
		return Application{}, fmt.Errorf("stale receiver binding")
	}
	return app, nil
}

// Reserve before Create. Retrying a lost response may only bind an existing
// policy matching the immutable request. Never recreate a lost policy.
func (r Registry) issue(ctx context.Context, app Application, approver types.UID, now time.Time) error {
	req := app.Request
	proof, err := decision(req)
	if err != nil {
		return err
	}
	want, err := app.Issue(proof, approver, now, nil)
	if err != nil {
		return err
	}
	var policy *unstructured.Unstructured
	switch stringAt(req, "status", "issuance", "phase") {
	case "":
		req, err = r.status(ctx, "appaccessrequests", req, "issuance", map[string]any{"phase": "Reserved"})
		if err != nil {
			return err
		}
		if !sameObject(req, app.Request, "AppAccessRequest") || stringAt(req, "status", "issuance", "phase") != "Reserved" {
			return fmt.Errorf("lost request reservation")
		}
		policy, err = r.resource("appaccesspolicies").Create(ctx, want, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
	case "Reserved":
		policy, err = r.Read(ctx, "appaccesspolicies", want.GetName())
	default:
		return nil
	}
	if err != nil {
		return err
	}
	if !Current(policy, "AppAccessPolicy") || policy.GetName() != want.GetName() || !SameSpec(want, policy) {
		return fmt.Errorf("unresolved policy reservation for %s", req.GetName())
	}
	_, err = r.status(ctx, "appaccessrequests", req, "issuance", map[string]any{"phase": "Bound", "policyUID": string(policy.GetUID())})
	return err
}

// RequestReconciler reads through the API server, including after every
// decision. Only the persisted approval may start a reservation.
type RequestReconciler struct {
	Registry               Registry
	Installation, Executor types.UID
}

func (w RequestReconciler) Reconcile(ctx context.Context, key reconcile.Request) (reconcile.Result, error) {
	var done reconcile.Result
	if key.Namespace != Namespace {
		return done, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r := w.Registry
	req, err := r.Read(ctx, "appaccessrequests", key.Name)
	if err != nil || req == nil {
		return done, err
	}
	if !Current(req, "AppAccessRequest") || req.GetResourceVersion() == "" {
		return done, fmt.Errorf("invalid stored request")
	}
	outcome := stringAt(req, "status", "decision", "outcome")
	phase := stringAt(req, "status", "issuance", "phase")
	pending := outcome == "" && phase == ""
	if !pending && (outcome != "Approved" || (phase != "" && phase != "Reserved")) {
		return done, nil
	}
	expires, err := time.Parse(time.RFC3339, stringAt(req, "spec", "expiresAt"))
	if err != nil || !time.Now().Before(expires) {
		return done, err
	}
	a, err := r.Guarded(ctx, w.Installation)
	if err != nil {
		return done, err
	}
	if w.Executor == "" || a.Writers[Executor] != w.Executor {
		return done, fmt.Errorf("access executor identity changed")
	}
	if pending && a.approvalMode != "automatic" {
		// Namespace mode changes do not produce a request event.
		return reconcile.Result{RequeueAfter: 30 * time.Second}, nil
	}
	app, err := a.liveApplication(ctx, r, req)
	if err != nil {
		return done, err
	}
	if !pending {
		return done, r.issue(ctx, app, w.Executor, time.Now())
	}
	value, err := app.automatic(w.Executor, time.Now())
	if err != nil || value == nil {
		return done, err
	}
	_, err = r.status(ctx, "appaccessrequests", req, "decision", value)
	return done, err
}
