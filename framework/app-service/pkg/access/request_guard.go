package access

import (
	"context"
	"reflect"
	"strings"

	admission "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// AdmitRequest separates submission, human decision and executor writes.
// The object sent by the client cannot assert who is approving it.
func (w RequestReconciler) AdmitRequest(ctx context.Context, req admission.AdmissionRequest, writers WriterGuard) bool {
	r := w.Registry
	if req.Name == "" || req.Resource.Resource != "appaccessrequests" || writers[Executor] != w.Executor || w.Executor == "" || w.Installation == "" {
		return false
	}
	var next, old unstructured.Unstructured
	if next.UnmarshalJSON(req.Object.Raw) != nil || next.GetName() != req.Name {
		return false
	}
	human := !strings.HasPrefix(req.UserInfo.Username, "system:")
	if req.Operation == admission.Create {
		if Standalone(&next) {
			return administrator(req) && next.GetLabels()[ReceiverNamespaceKey] != "" && !strings.HasPrefix(req.Name, "install-") && writers.Check(req) == nil
		}
		if strings.HasPrefix(stringAt(&next, "spec", "source", "namespace"), "os-") || stringAt(&next, "spec", "source", "serviceAccount") == "default" {
			return false
		}
		return !human && writers[Registrar] != "" && writers[Registrar] != w.Executor && writers.Check(req) == nil
	}
	if req.SubResource != "status" || req.Operation != admission.Update || old.UnmarshalJSON(req.OldObject.Raw) != nil ||
		!sameObject(&old, &next, "AppAccessRequest") || old.GetResourceVersion() == "" || old.GetResourceVersion() != next.GetResourceVersion() ||
		!SameSpec(&old, &next) || !reflect.DeepEqual(old.GetAnnotations(), next.GetAnnotations()) {
		return false
	}
	if err := writers.check(req, func() bool { return r.canReview(ctx, req) }); err != nil {
		return false
	}
	if !human && (req.UserInfo.UID != string(w.Executor) || req.UserInfo.Username != "system:serviceaccount:"+Namespace+":"+Executor) {
		return false
	}
	if human && (req.UserInfo.UID == "" || stringAt(&old, "metadata", "annotations", Group+"/submitted-by") == req.UserInfo.UID) {
		return false
	}
	before, _, _ := unstructured.NestedMap(old.Object, "status")
	after, _, _ := unstructured.NestedMap(next.Object, "status")
	field := ""
	for _, k := range []string{"review", "decision", "issuance"} {
		if !reflect.DeepEqual(before[k], after[k]) {
			if field != "" {
				return false
			}
			field = k
		}
		delete(before, k)
		delete(after, k)
	}
	if field == "" || len(before) != len(after) || len(before) > 0 && !reflect.DeepEqual(before, after) {
		return false
	}
	prev, outcome := stringAt(&old, "status", "decision", "outcome"), stringAt(&next, "status", "decision", "outcome")
	if field == "decision" && outcome == "Denied" {
		return human && prev == ""
	}
	if field == "decision" && outcome == "Withdrawn" {
		a, e := decision(&old)
		b, f := decision(&next)
		return human && prev == "Approved" && e == nil && f == nil && a == b
	}
	phase := stringAt(&old, "status", "issuance", "phase")
	to := stringAt(&next, "status", "issuance", "phase")
	uid := stringAt(&next, "status", "issuance", "policyUID")
	if field == "issuance" && to == "Revoked" {
		return !human && prev == "Withdrawn" && (phase == "Reserved" || phase == "Bound") && uid == stringAt(&old, "status", "issuance", "policyUID")
	}
	ns, err := r.VerifyExecutor(ctx, w.Installation, w.Executor)
	if err != nil {
		return false
	}
	app, err := r.ResolveApplication(ctx, &old, w.Installation)
	if err != nil {
		return false
	}
	switch field {
	case "review":
		expected, err := app.review(w.Executor)
		actual, _, _ := unstructured.NestedMap(next.Object, "status", "review")
		return !human && prev == "" && stringAt(&old, "status", "review", "scopeDigest") == "" && err == nil && reflect.DeepEqual(expected, actual)
	case "decision":
		if prev != "" || outcome != "Approved" || !app.reviewed(w.Executor) {
			return false
		}
		rec, err := decision(&next)
		auto := strings.HasPrefix(rec.Reference, "auto-")
		if err != nil || auto == human || auto && !w.canAutoApprove(ns) {
			return false
		}
		app.Request = &next
		return app.Approved(rec, w.Executor)
	case "issuance":
		rec, err := decision(&old)
		if human || err != nil || !app.Approved(rec, w.Executor) {
			return false
		}
		if to == "Reserved" {
			return phase == "" && uid == ""
		}
		if to != "Bound" || phase != "Reserved" || uid == "" {
			return false
		}
		p, err := r.Read(ctx, "appaccesspolicies", "request-"+string(old.GetUID()))
		if err != nil || p == nil || string(p.GetUID()) != uid || !controlledPolicy(p, &old) {
			return false
		}
		record, err := Issued(&next)
		if err != nil {
			return false
		}
		app.Request = &next
		_, err = app.InstanceScope(p, record, w.Executor)
		return err == nil
	}
	return false
}

func controlledPolicy(p, req *unstructured.Unstructured) bool {
	refs := p.GetOwnerReferences()
	return len(refs) == 1 && refs[0].UID == req.GetUID() && refs[0].Name == req.GetName() && refs[0].Kind == "AppAccessRequest" && refs[0].APIVersion == Group+"/"+Version && refs[0].Controller != nil && *refs[0].Controller
}
