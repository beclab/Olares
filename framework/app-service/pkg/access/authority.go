package access

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	admission "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

func (a Authority) application(ctx context.Context, r Registry, req *unstructured.Unstructured) (Application, error) {
	name, _, _ := unstructured.NestedString(req.Object, "spec", "targetRef")
	set, err := r.Read(ctx, "appcapabilitysets", name)
	if err != nil {
		return Application{}, err
	}
	target, err := PublishedReceiver(set)
	fence := a.Fences[target.Namespace]
	if err != nil || a.inactive(set) || !fence.Mesh || fence.UID != target.NamespaceUID || !r.checkSources(ctx, set, target) {
		return Application{}, fmt.Errorf("unbound target")
	}
	src, _, _ := unstructured.NestedStringMap(req.Object, "spec", "source")
	ns := src["namespace"]
	w, err := r.Source(ctx, ns, a.Fences[ns].UID, src)
	if err != nil {
		return Application{}, err
	}
	instance := Application{Request: req, Set: set, Source: w.Instance, Target: target}
	return instance, instance.validate()
}

func (a Authority) release(ctx context.Context, r Registry, obj *unstructured.Unstructured) bool {
	if a.inactive(obj) {
		return false
	}
	if obj.GetKind() == "AppCapabilitySet" {
		ns := stringAt(obj, "spec", "target", "namespace")
		f := a.Fences[ns]
		live, err := r.Receiver(ctx, obj, f.UID)
		if err != nil || !f.Mesh {
			return false
		}
		if obj.GetUID() != "" && Published(obj) {
			target, err := PublishedReceiver(obj)
			if err != nil || !reflect.DeepEqual(target, live) {
				return false
			}
		}
		return r.checkSources(ctx, obj, live)
	}
	return a.releasePolicy(ctx, r, obj)
}

func (a Authority) releasePolicy(ctx context.Context, r Registry, obj *unstructured.Unstructured) bool {
	name := stringAt(obj, "spec", "system", "targetRef")
	if name == "" || stringAt(obj, "spec", "desiredState") != "Active" {
		return false
	}
	set, err := r.Read(ctx, "appcapabilitysets", name)
	// Both specs can arrive in one apply, before the first status update.
	if err != nil || !Current(set, setKind) || !a.release(ctx, r, set) {
		return false
	}
	_, err = systemMatches(set, obj)
	return err == nil
}

func withdrawal(req admission.AdmissionRequest) bool {
	return req.Operation == admission.Delete && req.Resource.Group == "policy.linkerd.io" && req.Resource.Resource == "authorizationpolicies" && req.SubResource == ""
}

// Admit is read-only. Schema and transition validation remain mandatory
// in the API server. A denial or withdrawal never needs a live receiver.
func (a Authority) Admit(ctx context.Context, r Registry, req admission.AdmissionRequest) bool {
	if ctx.Err() != nil || a.withdrawOnly && !withdrawal(req) {
		return false
	}
	if req.Resource.Group != Group {
		return a.fenced(ctx, r, req)
	}
	obj := new(unstructured.Unstructured)
	if obj.UnmarshalJSON(req.Object.Raw) != nil || obj.GetName() == "" || obj.GetName() != req.Name || len(obj.GetOwnerReferences()) != 0 || len(obj.GetFinalizers()) != 0 {
		return false
	}
	if req.SubResource == "" && req.Operation == admission.Create && (a.inventory.pin(obj) != "" || !declared(obj)) {
		return false
	}
	if req.SubResource == "" && helmOwner(obj) && (req.Operation == admission.Create || !administrator(req) || stringAt(obj, "spec", "desiredState") != "Revoked") {
		return a.admitDeclaration(ctx, r, req, obj)
	}
	if a.Writers.check(req, func() bool { return r.canReview(ctx, req) }) != nil {
		return false
	}
	if req.Operation == admission.Update {
		old := new(unstructured.Unstructured)
		if old.UnmarshalJSON(req.OldObject.Raw) != nil || !sameObject(obj, old, obj.GetKind()) {
			return false
		}
		if req.SubResource == "status" {
			if !reflect.DeepEqual(old.Object["spec"], obj.Object["spec"]) || !a.statusChange(ctx, r, req, old, obj) {
				return false
			}
		} else {
			if helmOwner(old) != helmOwner(obj) || old.GetAnnotations()[installation] != obj.GetAnnotations()[installation] || !reflect.DeepEqual(old.Object["status"], obj.Object["status"]) {
				return false
			}
			if reflect.DeepEqual(old.Object["spec"], obj.Object["spec"]) {
				return obj.GetKind() == "AppCapabilitySet" || stringAt(obj, "spec", "system", "targetRef") != ""
			}
			state, _, _ := unstructured.NestedString(obj.Object, "spec", "desiredState")
			if state != "Revoked" {
				return a.inventory.pin(old) == "" && canRevise(old, obj) && a.release(ctx, r, obj)
			}
			if unstructured.SetNestedField(old.Object, "Revoked", "spec", "desiredState") != nil {
				return false
			}
			return reflect.DeepEqual(old.Object["spec"], obj.Object["spec"])
		}
	}
	switch obj.GetKind() {
	case "AppCapabilitySet":
		return a.release(ctx, r, obj)
	case "AppAccessRequest":
		if req.SubResource == "status" {
			return true // Already validated against the stored request.
		}
		_, err := a.liveApplication(ctx, r, obj)
		return err == nil
	case "AppAccessPolicy":
		if req.SubResource == "status" {
			phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
			return phase != "Verified"
		}
		name, _, _ := unstructured.NestedString(obj.Object, "spec", "requestRef")
		if name == "" {
			return a.releasePolicy(ctx, r, obj)
		}
		request, err := r.Read(ctx, "appaccessrequests", name)
		if err != nil || !Current(request, "AppAccessRequest") {
			return false
		}
		app, err := a.liveApplication(ctx, r, request)
		if err != nil {
			return false
		}
		receipt, err := decision(request)
		if err != nil {
			return false
		}
		if stringAt(request, "status", "issuance", "phase") != "Reserved" {
			return false
		}
		want, err := app.Issue(receipt, a.Writers[Executor], nil)
		return err == nil && want.GetName() == obj.GetName() && SameSpec(want, obj)
	}
	return false
}

// A shared service account still has to perform one transition per write.
func (a Authority) statusChange(ctx context.Context, r Registry, req admission.AdmissionRequest, old, next *unstructured.Unstructured) bool {
	before, _, _ := unstructured.NestedMap(old.Object, "status")
	after, _, _ := unstructured.NestedMap(next.Object, "status")
	executor := a.Writers[Executor]
	controller := executor != "" && types.UID(req.UserInfo.UID) == executor &&
		req.UserInfo.Username == "system:serviceaccount:"+Namespace+":"+Executor
	if next.GetKind() == "AppAccessRequest" {
		decisionChanged := !reflect.DeepEqual(before["decision"], after["decision"])
		issuanceChanged := !reflect.DeepEqual(before["issuance"], after["issuance"])
		if !reflect.DeepEqual(before["review"], after["review"]) {
			if !controller || len(before) != 0 || len(after) != 1 || after["review"] == nil {
				return false
			}
			app, err := a.liveApplication(ctx, r, old)
			if err != nil {
				return false
			}
			field, want, err := a.proposal(app)
			return err == nil && field == "review" && reflect.DeepEqual(want, after["review"])
		}
		if decisionChanged == issuanceChanged {
			return false
		}
		if decisionChanged {
			// The writer guard admitted only the enrolled executor or a reviewer.
			return a.admitDecision(ctx, r, old, next, !controller)
		}
		return controller && a.admitIssuance(ctx, r, old, next)
	}
	if !controller {
		return false
	}
	if reflect.DeepEqual(before["publication"], after["publication"]) {
		if next.GetKind() == setKind {
			history, pending, err := routeHistory(old)
			return err == nil && pending && Published(old) && len(after) == 2 && reflect.DeepEqual(history, after["routeHistory"])
		}
		return next.GetKind() == "AppAccessPolicy" && (Published(old) || stringAt(old, "spec", "requestRef") != "")
	}
	if !Published(next) || !a.release(ctx, r, next) {
		return false
	}
	if before["publication"] == nil {
		if len(after) != 1 {
			return false
		}
	} else {
		if !Published(old) || (len(after) != 1 && (next.GetKind() != setKind || len(after) != 2 || !reflect.DeepEqual(before["routeHistory"], after["routeHistory"]))) {
			return false
		}
	}
	if next.GetKind() == "AppCapabilitySet" {
		return true
	}
	if before["publication"] != nil && stringAt(old, "status", "publication", "targetUID") != stringAt(next, "status", "publication", "targetUID") {
		return false
	}
	digest, err := a.sourceDigest(ctx, r, next)
	if err != nil || digest != stringAt(next, "status", "publication", "sourceDigest") {
		return false
	}
	name := stringAt(next, "spec", "system", "targetRef")
	set, err := r.Read(ctx, "appcapabilitysets", name)
	return name != "" && err == nil && Published(set) && string(set.GetUID()) == stringAt(next, "status", "publication", "targetUID")
}

// Denial and withdrawal must remain available even after a receiver is lost.
// The CRD also enforces receipt immutability and terminal transitions.
func (a Authority) admitDecision(ctx context.Context, r Registry, old, next *unstructured.Unstructured, manual bool) bool {
	prior := stringAt(old, "status", "decision", "outcome")
	switch stringAt(next, "status", "decision", "outcome") {
	case "Denied":
		return manual && prior == ""
	case "Withdrawn":
		before, err := decision(old)
		after, e := decision(next)
		return manual && prior == "Approved" && err == nil && e == nil && before == after
	case "Approved":
		if prior != "" || stringAt(old, "status", "issuance", "phase") != "" {
			return false
		}
	default:
		return false
	}
	app, err := a.liveApplication(ctx, r, next)
	if err != nil {
		return false
	}
	executor := a.Writers[Executor]
	review, found, err := unstructured.NestedMap(old.Object, "status", "review")
	if err != nil || (a.approvalMode != "manual" && a.approvalMode != "automatic") {
		return false
	}
	if !manual {
		// Recompute from the stored request. A pending review is never
		// converted into an automatic approval by a mode change.
		app.Request = old
		field, want, err := a.proposal(app)
		actual, _, _ := unstructured.NestedMap(next.Object, "status", "decision")
		return !found && err == nil && field == "decision" && reflect.DeepEqual(want, actual)
	}
	if !found {
		return false
	}
	want, err := app.review(executor)
	if err != nil || !reflect.DeepEqual(review, want) {
		return false
	}
	rec, err := decision(next)
	return err == nil && !strings.HasPrefix(rec.Reference, "auto-") && app.Approved(rec, executor)
}

func (a Authority) admitIssuance(ctx context.Context, r Registry, old, next *unstructured.Unstructured) bool {
	from, to := stringAt(old, "status", "issuance", "phase"), stringAt(next, "status", "issuance", "phase")
	prior, uid := stringAt(old, "status", "issuance", "policyUID"), stringAt(next, "status", "issuance", "policyUID")
	if to == "Revoked" {
		return (from == "Reserved" || from == "Bound") && uid == prior
	}
	rec, err := decision(old)
	if err != nil {
		return false
	}
	app, err := a.liveApplication(ctx, r, old)
	if err != nil || !app.Approved(rec, a.Writers[Executor]) {
		return false
	}
	switch to {
	case "Reserved":
		return from == "" && uid == ""
	case "Bound":
		if from != "Reserved" || uid == "" {
			return false
		}
		policy, err := r.Read(ctx, "appaccesspolicies", "request-"+string(next.GetUID()))
		return err == nil && Current(policy, "AppAccessPolicy") && string(policy.GetUID()) == uid && stringAt(policy, "spec", "requestRef") == next.GetName() && stringAt(policy, "spec", "desiredState") == "Active"
	}
	return false
}
