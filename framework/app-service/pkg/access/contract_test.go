package access

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestApprovalReference(t *testing.T) {
	var req unstructured.Unstructured
	if err := req.UnmarshalJSON([]byte(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppAccessRequest","metadata":{"name":"r","namespace":"os-app-access","uid":"uid-1"},"spec":{"expiresAt":"2026-12-15T08:00:00+08:00"},"status":{"decision":{"outcome":"Approved","receiptRef":"receipt-1"}}}`)); err != nil {
		t.Fatal(err)
	}
	expiry := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	before := expiry.Add(-time.Nanosecond)
	if ref, ok := ApprovalReference(&req, before); !ok || ref != "receipt-1" {
		t.Fatal(ref, ok)
	}
	deny := func(r *unstructured.Unstructured, now time.Time) {
		t.Helper()
		if ref, ok := ApprovalReference(r, now); ok || ref != "" {
			t.Fatal("unexpected receipt")
		}
	}
	deny(nil, before)
	deny(&req, time.Time{})
	deny(&req, expiry)
	deny(&req, expiry.Add(time.Second))
	for _, change := range []func(*unstructured.Unstructured){
		func(r *unstructured.Unstructured) { r.SetAPIVersion(Group + "/v1alpha1") },
		func(r *unstructured.Unstructured) { r.SetNamespace("other") },
		func(r *unstructured.Unstructured) { r.SetUID("") },
		func(r *unstructured.Unstructured) { delete(r.Object, "status") },
		func(r *unstructured.Unstructured) {
			unstructured.RemoveNestedField(r.Object, "status", "decision", "receiptRef")
		},
		func(r *unstructured.Unstructured) { unstructured.RemoveNestedField(r.Object, "spec", "expiresAt") },
	} {
		r := req.DeepCopy()
		change(r)
		deny(r, before)
	}
	for _, outcome := range []string{"Denied", "Withdrawn", "Pending"} {
		if err := unstructured.SetNestedField(req.Object, outcome, "status", "decision", "outcome"); err != nil {
			t.Fatal(err)
		}
		deny(&req, before)
	}
}
