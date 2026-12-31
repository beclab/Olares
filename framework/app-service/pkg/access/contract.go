// Package access verifies namespaced HTTP capabilities and their grants.
package access

import "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

const (
	Group      = "access.olares.io"
	Version    = "v1alpha1"
	setKind    = "AppCapabilitySet"
	policyKind = "AppAccessPolicy"
	Namespace  = "os-app-access"
)

// Standalone declarations are submitted by the installation administrator.
// Admission reserves this marker. It never constitutes approval of a request.
func Standalone(o *unstructured.Unstructured) bool {
	return o != nil && o.GetLabels()["app.kubernetes.io/managed-by"] == "olares-access" &&
		o.GetAnnotations()["meta.helm.sh/release-name"] == ""
}

// Current checks the object envelope before resolving any references. The
// caller must still validate the schema, provenance and registered UID.
func Current(obj *unstructured.Unstructured, kind string) bool {
	return obj != nil && obj.GetAPIVersion() == Group+"/"+Version && obj.GetKind() == kind &&
		obj.GetNamespace() == Namespace && obj.GetName() != "" && obj.GetUID() != "" && obj.GetDeletionTimestamp() == nil
}

// Pending verification of the approval receipt and live bindings, even a
// matching result here is insufficient to authorize a request.
func ApprovalReference(request *unstructured.Unstructured) (string, bool) {
	if !Current(request, "AppAccessRequest") {
		return "", false
	}
	outcome, _, _ := unstructured.NestedString(request.Object, "status", "decision", "outcome")
	ref, _, _ := unstructured.NestedString(request.Object, "status", "decision", "receiptRef")
	if outcome != "Approved" || ref == "" {
		return "", false
	}
	return ref, true
}
