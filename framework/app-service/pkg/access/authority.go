package access

import (
	"context"
	"fmt"
	"reflect"
	"time"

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
	if err != nil || !fence.Mesh || fence.UID != target.NamespaceUID || !r.checkSources(ctx, set, target) {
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
	name := stringAt(obj, "spec", "system", "targetRef")
	if name == "" || stringAt(obj, "spec", "desiredState") != "Active" {
		return false
	}
	set, err := r.Read(ctx, "appcapabilitysets", name)
	// Both specs can arrive in one apply, before the first status update.
	if err != nil || !Current(set, "AppCapabilitySet") || !a.release(ctx, r, set) {
		return false
	}
	_, err = systemMatches(set, obj)
	return err == nil
}

// Admit is read-only. Schema and transition validation remain mandatory
// in the API server. A denial or withdrawal never needs a live receiver.
func (a Authority) Admit(ctx context.Context, r Registry, req admission.AdmissionRequest, now time.Time) bool {
	if ctx.Err() != nil || now.IsZero() {
		return false
	}
	if req.Resource.Group != Group {
		return a.fenced(ctx, r, req)
	}
	if a.Writers.Check(req) != nil {
		return false
	}
	obj := new(unstructured.Unstructured)
	if obj.UnmarshalJSON(req.Object.Raw) != nil || obj.GetName() == "" || obj.GetName() != req.Name || len(obj.GetOwnerReferences()) != 0 || len(obj.GetFinalizers()) != 0 {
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
			if reflect.DeepEqual(old.Object["spec"], obj.Object["spec"]) {
				return obj.GetKind() == "AppCapabilitySet" || stringAt(obj, "spec", "system", "targetRef") != ""
			}
			state, _, _ := unstructured.NestedString(obj.Object, "spec", "desiredState")
			if state != "Revoked" {
				return false
			}
			if unstructured.SetNestedField(old.Object, "Revoked", "spec", "desiredState") != nil {
				return false
			}
			return reflect.DeepEqual(old.Object["spec"], obj.Object["spec"])
		}
	}
	if req.SubResource == "status" && req.UserInfo.UID == string(a.Writers[Issuer]) && stringAt(obj, "status", "issuance", "phase") == "Revoked" {
		return true
	}
	switch obj.GetKind() {
	case "AppCapabilitySet":
		return a.release(ctx, r, obj)
	case "AppAccessRequest":
		if req.SubResource == "status" {
			outcome, _, _ := unstructured.NestedString(obj.Object, "status", "decision", "outcome")
			if outcome == "Denied" || outcome == "Withdrawn" {
				return true
			}
		}
		if req.Operation == admission.Create {
			raw, _, _ := unstructured.NestedString(obj.Object, "spec", "expiresAt")
			expires, err := time.Parse(time.RFC3339, raw)
			if err != nil || !now.Before(expires) {
				return false
			}
		}
		app, err := a.application(ctx, r, obj)
		if err != nil {
			return false
		}
		if req.Operation == admission.Create {
			return true
		}
		rec, err := decision(obj)
		return err == nil && app.Approved(rec, a.Writers[Approver], now)
	case "AppAccessPolicy":
		if req.SubResource == "status" {
			phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
			return phase != "Verified"
		}
		name, _, _ := unstructured.NestedString(obj.Object, "spec", "requestRef")
		if name == "" {
			return a.release(ctx, r, obj)
		}
		request, err := r.Read(ctx, "appaccessrequests", name)
		if err != nil || !Current(request, "AppAccessRequest") {
			return false
		}
		app, err := a.application(ctx, r, request)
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
		want, err := app.Issue(receipt, a.Writers[Approver], now, nil)
		return err == nil && want.GetName() == obj.GetName() && SameSpec(want, obj)
	}
	return false
}

// Validate the field boundary even when two writers share /status.
func (a Authority) statusChange(ctx context.Context, r Registry, req admission.AdmissionRequest, old, next *unstructured.Unstructured) bool {
	before, _, _ := unstructured.NestedMap(old.Object, "status")
	after, _, _ := unstructured.NestedMap(next.Object, "status")
	writer := types.UID(req.UserInfo.UID)
	switch writer {
	case a.Writers[Executor]:
		if reflect.DeepEqual(before["publication"], after["publication"]) {
			return next.GetKind() == "AppAccessPolicy" && (Published(old) || stringAt(old, "spec", "requestRef") != "")
		}
		if before["publication"] != nil || len(after) != 1 || !Published(next) || !a.release(ctx, r, next) {
			return false
		}
		if next.GetKind() == "AppCapabilitySet" {
			return true
		}
		digest, err := a.sourceDigest(ctx, r, next)
		if err != nil || digest != stringAt(next, "status", "publication", "sourceDigest") {
			return false
		}
		name := stringAt(next, "spec", "system", "targetRef")
		set, err := r.Read(ctx, "appcapabilitysets", name)
		return name != "" && err == nil && Published(set) && string(set.GetUID()) == stringAt(next, "status", "publication", "targetUID")
	case a.Writers[Approver]:
		return next.GetKind() == "AppAccessRequest" && reflect.DeepEqual(before["issuance"], after["issuance"])
	case a.Writers[Issuer]:
		if next.GetKind() != "AppAccessRequest" || !reflect.DeepEqual(before["decision"], after["decision"]) || stringAt(next, "status", "issuance", "phase") != "Revoked" && stringAt(next, "status", "decision", "outcome") != "Approved" {
			return false
		}
		from, to := stringAt(old, "status", "issuance", "phase"), stringAt(next, "status", "issuance", "phase")
		prior, uid := stringAt(old, "status", "issuance", "policyUID"), stringAt(next, "status", "issuance", "policyUID")
		switch to {
		case "Reserved":
			return from == "" && uid == ""
		case "Revoked":
			return (from == "Reserved" || from == "Bound") && uid == prior
		case "Bound":
			policy, err := r.Read(ctx, "appaccesspolicies", "request-"+string(next.GetUID()))
			return err == nil && from == "Reserved" && Current(policy, "AppAccessPolicy") && string(policy.GetUID()) == uid && stringAt(policy, "spec", "requestRef") == next.GetName() && stringAt(policy, "spec", "desiredState") == "Active"
		}
	}
	return false
}
