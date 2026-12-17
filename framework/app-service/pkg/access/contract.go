// Package access verifies namespaced HTTP capabilities and their grants.
package access

import (
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	Group     = "access.olares.io"
	Version   = "v1alpha2"
	Namespace = "os-app-access"
)

// Current checks the object envelope before resolving any references. The
// caller must still validate the schema, provenance and registered UID.
func Current(obj *unstructured.Unstructured, kind string) bool {
	return obj != nil && obj.GetAPIVersion() == Group+"/"+Version && obj.GetKind() == kind &&
		obj.GetNamespace() == Namespace && obj.GetName() != "" && obj.GetUID() != "" && obj.GetDeletionTimestamp() == nil
}

// Pending verification of the approval receipt and live bindings, even a
// matching result here is insufficient to authorize a request.
func ApprovalReference(request *unstructured.Unstructured, now time.Time) (string, bool) {
	if !Current(request, "AppAccessRequest") || now.IsZero() {
		return "", false
	}
	outcome, _, _ := unstructured.NestedString(request.Object, "status", "decision", "outcome")
	ref, _, _ := unstructured.NestedString(request.Object, "status", "decision", "receiptRef")
	raw, _, _ := unstructured.NestedString(request.Object, "spec", "expiresAt")
	expiry, err := time.Parse(time.RFC3339, raw)
	if err != nil || !now.Before(expiry) || outcome != "Approved" || ref == "" {
		return "", false
	}
	return ref, true
}
