package access

import (
	"context"
	"fmt"
	"reflect"
	"time"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// A review identifies the exact scope for a manual decision. A stale
// preview cannot authorize a changed scope.
func (app Application) review(executor types.UID) (map[string]any, error) {
	if executor == "" {
		return nil, fmt.Errorf("missing approval identity")
	}
	digest, err := app.Scope()
	if err != nil {
		return nil, err
	}
	return map[string]any{"approverUID": string(executor), "scopeDigest": fmt.Sprintf("%x", digest)}, nil
}

// Every requested capability must explicitly allow the registered instance.
// An omitted allow-list permits review only, even in an otherwise eligible batch.
func (app Application) autoEligible() bool {
	if app.Set == nil || app.Request == nil || app.Source.NamespaceType != "" && app.Source.NamespaceType != "Platform" && !(Standalone(app.Request) && app.Source.NamespaceType == "UserSpace") {
		return false
	}
	defs, err := capabilityIndex(app.Set)
	names, _, e := unstructured.NestedStringSlice(app.Request.Object, "spec", "capabilities")
	if err != nil || e != nil || len(names) == 0 {
		return false
	}
	src := app.requestSource()
	for _, name := range names {
		c := defs[name]
		if _, exact := c.sources[src]; !exact {
			return false
		}
	}
	return true
}

func (app Application) reviewed(executor types.UID) bool {
	want, err := app.review(executor)
	if err != nil {
		return false
	}
	seen, ok, err := unstructured.NestedMap(app.Request.Object, "status", "review")
	return err == nil && ok && reflect.DeepEqual(want, seen)
}

// Reserve before Create. Retrying a lost response may only bind an existing
// policy matching the immutable request. Never recreate a lost policy.
func (r Registry) issue(ctx context.Context, app Application, approver types.UID) error {
	req := app.Request
	proof, err := decision(req)
	if err != nil {
		return err
	}
	want, err := app.Issue(proof, approver, nil)
	if err != nil {
		return err
	}
	var policy *unstructured.Unstructured
	switch stringAt(req, "status", "issuance", "phase") {
	case "":
		if existing, e := r.Read(ctx, "appaccesspolicies", want.GetName()); e != nil || existing != nil {
			return fmt.Errorf("policy name already occupied or unreadable")
		}
		req, err = r.status(ctx, "appaccessrequests", req, "issuance", map[string]any{"phase": "Reserved"})
		if err != nil {
			return err
		}
		if !sameObject(req, app.Request, "AppAccessRequest") || !SameSpec(req, app.Request) || stringAt(req, "status", "decision", "outcome") != "Approved" || stringAt(req, "status", "issuance", "phase") != "Reserved" {
			return fmt.Errorf("lost request reservation")
		}

		owner := metav1.NewControllerRef(req, req.GroupVersionKind())
		owner.BlockOwnerDeletion = nil
		want.SetOwnerReferences([]metav1.OwnerReference{*owner})
		policy, err = r.resource("appaccesspolicies").Create(ctx, want, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
	case "Reserved":
		policy, err = r.Read(ctx, "appaccesspolicies", want.GetName())
	default:
		return nil
	}
	if err != nil {
		return err
	}
	if !Current(policy, "AppAccessPolicy") || policy.GetName() != want.GetName() || !SameSpec(want, policy) || !controlledPolicy(policy, req) {
		return fmt.Errorf("unresolved policy reservation for %s", req.GetName())
	}
	_, err = r.status(ctx, "appaccessrequests", req, "issuance", map[string]any{"phase": "Bound", "policyUID": string(policy.GetUID())})
	return err
}

// RequestReconciler runs one durable transition per observation. Automatic
// decisions also require an earlier persisted review of the same live scope.
type RequestReconciler struct {
	Registry               Registry
	Installation, Executor types.UID
	Automatic              bool
}

// The namespace may require manual review even when automatic approval is
// enabled in Helm. Recheck the live mode at both proposal and admission.
func (w RequestReconciler) canAutoApprove(ns *core.Namespace) bool {
	mode, configured := ns.Annotations[Group+"/approval-mode"]
	return w.Automatic && ns.Labels[Group+"/managed"] == "true" && (!configured || mode == "automatic")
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
	ns, err := r.VerifyExecutor(ctx, w.Installation, w.Executor)
	if err != nil {
		return done, err
	}
	switch stringAt(req, "status", "decision", "outcome") {
	case "Denied":
		return done, nil
	case "Withdrawn":
		return done, r.withdraw(ctx, req)
	case "Approved":
		if phase := stringAt(req, "status", "issuance", "phase"); phase == "Bound" || phase == "Revoked" {
			return done, nil
		}
		app, err := r.ResolveApplication(ctx, req, w.Installation)
		if err != nil {
			return done, err
		}
		return done, r.issue(ctx, app, w.Executor)
	case "":
		app, err := r.ResolveApplication(ctx, req, w.Installation)
		if err != nil {
			return done, err
		}
		field, value, err := app.proposal(w.Executor, w.canAutoApprove(ns))
		if err != nil || field == "" {
			return done, err
		}
		_, err = r.status(ctx, "appaccessrequests", req, field, value)
		return done, err
	default:
		return done, fmt.Errorf("invalid decision")
	}
}

func (app Application) proposal(executor types.UID, auto bool) (string, map[string]any, error) {
	value, err := app.review(executor)
	if err != nil {
		return "", nil, err
	}
	if _, exists, err := unstructured.NestedFieldNoCopy(app.Request.Object, "status", "review"); err != nil {
		return "", nil, err
	} else if !exists {
		return "review", value, nil
	}
	if !app.reviewed(executor) {
		return "", nil, fmt.Errorf("stale scope needs a new request")
	}
	if !auto || !app.autoEligible() {
		return "", nil, nil
	}
	value["outcome"] = "Approved"
	value["receiptRef"] = "auto-" + string(app.Request.GetUID())
	return "decision", value, nil
}

// Record withdrawal before touching policy spec. Even a lost or conflicting
// policy write cannot make the request eligible for another issuance.
func (r Registry) withdraw(ctx context.Context, req *unstructured.Unstructured) error {
	phase := stringAt(req, "status", "issuance", "phase")
	if phase == "" {
		return nil
	}
	uid := stringAt(req, "status", "issuance", "policyUID")
	if phase != "Revoked" {
		v := map[string]any{"phase": "Revoked"}
		if uid != "" {
			v["policyUID"] = uid
		}
		_, err := r.status(ctx, "appaccessrequests", req, "issuance", v)
		return err
	}
	if uid == "" {
		return nil
	}
	p, err := r.Read(ctx, "appaccesspolicies", "request-"+string(req.GetUID()))
	if err != nil || p == nil {
		return err
	}
	if string(p.GetUID()) != uid || !controlledPolicy(p, req) || stringAt(p, "spec", "requestRef") != req.GetName() {
		return fmt.Errorf("replaced policy")
	}
	if stringAt(p, "spec", "desiredState") == "Revoked" {
		return nil
	}
	if err := unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"); err != nil {
		return err
	}
	_, err = r.resource("appaccesspolicies").Update(ctx, p, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
	return err
}
