package access

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Application is resolved from current, schema-validated resources after
// independent source registration and receiver verification.
type Application struct {
	Request, Set *unstructured.Unstructured
	Source       Instance
	Target       Receiver
}

// Receipt is bound to the approver-only decision and the resolved scope.
type Receipt struct {
	Reference   string
	ApproverUID types.UID
	Scope       [sha256.Size]byte
}

func (a Application) validate() error {
	if a.Request == nil || !a.Source.complete() || a.Target.registration(a.Set) != nil {
		return fmt.Errorf("incomplete application")
	}
	spec, _, _ := unstructured.NestedMap(a.Request.Object, "spec")
	source, _, _ := unstructured.NestedStringMap(spec, "source")
	names, _, _ := unstructured.NestedStringSlice(spec, "capabilities")
	if source["namespace"] != a.Source.Namespace || source["application"] != a.Source.Application || source["serviceAccount"] != a.Source.Account || spec["targetRef"] != a.Set.GetName() || len(names) == 0 {
		return fmt.Errorf("application does not match registered resources")
	}
	pins := a.Request.GetAnnotations()
	for key, id := range map[string]types.UID{WorkloadKey: a.Source.WorkloadUID, AccountKey: a.Source.AccountUID, Group + "/source-uid": a.Source.InstallationUID, Group + "/target-uid": a.Set.GetUID()} {
		if v, present := pins[key]; present && (id == "" || v != string(id)) {
			return fmt.Errorf("request registration changed")
		}
	}
	_, err := a.requestMatches(names)
	return err
}

func (a Application) requestMatches(names []string) ([]HTTPMatch, error) {
	// A request cannot opt into the platform's system grant path.
	return resolveFor(a.Set, names, &sourceRule{kind: "AppInstance", namespace: a.Source.Namespace,
		application: a.Source.Application, account: a.Source.Account})
}

func (a Application) Scope() ([sha256.Size]byte, error) {
	var zero [sha256.Size]byte
	if !Current(a.Request, "AppAccessRequest") {
		return zero, fmt.Errorf("missing stored request")
	}
	if err := a.validate(); err != nil {
		return zero, err
	}
	spec := a.Request.Object["spec"]
	// Exclude status and resourceVersion. Include both immutable specs,
	// purpose, expiration, named service, listener and all resolved UIDs.
	raw, err := json.Marshal([]any{Group, Version, Namespace, a.Request.GetName(), a.Request.GetUID(), spec, a.Set.GetUID(), defaultedSpec(a.Set), a.Source, a.Target})
	if err != nil {
		return zero, err
	}
	return sha256.Sum256(raw), nil
}

func (a Application) Approved(receipt Receipt, approver types.UID, now time.Time) bool {
	ref, ok := ApprovalReference(a.Request, now)
	if !ok || approver == "" || receipt.ApproverUID != approver || ref != receipt.Reference {
		return false
	}
	digest, err := a.Scope()
	proof, e := decision(a.Request)
	return e == nil && proof == receipt && err == nil && digest == receipt.Scope
}
