package access

import (
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Issuance is stored on the request. The controller must reserve the
// request once with compare-and-swap before creating the policy, then
// persist the UID returned by Create. An ambiguous create stays blocked.
type Issuance struct {
	Receipt   Receipt
	PolicyUID types.UID
	Revoked   bool
}

func (a Application) Issue(receipt Receipt, approver types.UID, prior *Issuance) (*unstructured.Unstructured, error) {
	if prior != nil || !a.Approved(receipt, approver) {
		return nil, fmt.Errorf("already reserved or not approved")
	}
	p := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": Group + "/" + Version, "kind": "AppAccessPolicy",
		"spec": map[string]any{"requestRef": a.Request.GetName(), "desiredState": "Active"},
	}}
	p.SetName("request-" + string(a.Request.GetUID()))
	p.SetNamespace(Namespace)
	return p, nil
}

// InstanceScope rechecks approval and the durable revocation record
// independently of the policy status and of controller process lifetime.
func (a Application) InstanceScope(policy *unstructured.Unstructured, record Issuance, approver types.UID) ([]HTTPMatch, error) {
	if record.Revoked || !Current(policy, "AppAccessPolicy") || record.PolicyUID != policy.GetUID() || !a.Approved(record.Receipt, approver) {
		return nil, fmt.Errorf("inactive issuance")
	}
	spec, _, _ := unstructured.NestedMap(policy.Object, "spec")
	if policy.GetName() != "request-"+string(a.Request.GetUID()) || len(spec) != 2 || spec["desiredState"] != "Active" || spec["requestRef"] != a.Request.GetName() {
		return nil, fmt.Errorf("policy does not match issuance")
	}
	names, _, _ := unstructured.NestedStringSlice(a.Request.Object, "spec", "capabilities")
	return a.requestMatches(names)
}
