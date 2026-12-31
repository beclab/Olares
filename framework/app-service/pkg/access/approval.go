package access

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

const TargetGenerationKey = Group + "/target-generation"

// Application is resolved from current, schema-validated resources after
// independent source registration and receiver verification.
type Application struct {
	Selector             map[string]string
	Request, Set         *unstructured.Unstructured
	Source               Instance
	OwnerUID, ManagerUID types.UID
	Target               Receiver
}

// Receipt is bound to the enrolled executor and the resolved scope.
type Receipt struct {
	Reference   string
	ApproverUID types.UID
	Scope       [sha256.Size]byte
}

func (a Application) validate() error {
	if a.Request == nil || a.OwnerUID == "" || a.ManagerUID == "" || !a.Source.complete() || a.Target.registration(a.Set) != nil {
		return fmt.Errorf("incomplete application")
	}
	spec, _, _ := unstructured.NestedMap(a.Request.Object, "spec")
	source, _, _ := unstructured.NestedStringMap(spec, "source")
	names, _, _ := unstructured.NestedStringSlice(spec, "capabilities")
	if source["namespace"] != a.Source.Namespace || source["application"] != a.Source.Application || accountName(source["namespace"], source["serviceAccount"]) != a.Source.Account || spec["targetRef"] != a.Set.GetName() || len(names) == 0 {
		return fmt.Errorf("application does not match registered resources")
	}
	pins := a.Request.GetAnnotations()
	if gen, ok := pins[TargetGenerationKey]; ok && gen != strconv.FormatInt(a.Set.GetGeneration(), 10) {
		return fmt.Errorf("requested capabilities changed")
	}
	for key, id := range map[string]types.UID{WorkloadKey: a.Source.WorkloadUID, AccountKey: a.Source.AccountUID, Group + "/source-uid": a.Source.InstallationUID, Group + "/target-uid": a.Set.GetUID()} {
		if v, present := pins[key]; present && (id == "" || v != string(id)) {
			return fmt.Errorf("request registration changed")
		}
	}
	_, err := a.requestMatches(names)
	return err
}

func (a Application) requestMatches(names []string) ([]HTTPMatch, error) {
	rule := a.requestSource()
	if rule.kind == "Platform" && (!Standalone(a.Request) || !requestPlatform(rule.namespace, rule.application, rule.account) || a.Source.Owner != "platform" || rule.account == "default") {
		return nil, ErrSourceNotAllowed
	}
	return resolveFor(a.Set, names, &rule)
}

func (a Application) requestSource() sourceRule {
	rule := sourceRule{kind: "AppInstance", namespace: a.Source.Namespace, application: a.Source.Application, account: a.Source.Account}
	if a.Source.NamespaceType == "Platform" {
		rule.kind = "Platform"
	} else if Standalone(a.Request) && a.Source.NamespaceType == "UserSpace" {
		rule.kind, rule.namespace = "SystemApp", ""
	}
	return rule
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
	// Include the revision so a rollback also needs an independent review.
	scope := []any{Group, Version, Namespace, a.Request.GetName(), a.Request.GetUID(), spec, a.Set.GetUID(), a.Set.GetGeneration(), defaultedSpec(a.Set), a.Source, a.Target, a.OwnerUID, a.ManagerUID}
	raw, err := json.Marshal(scope)
	if err != nil {
		return zero, err
	}
	return sha256.Sum256(raw), nil
}

func (a Application) Approved(receipt Receipt, approver types.UID) bool {
	ref, ok := ApprovalReference(a.Request)
	if !ok || approver == "" || receipt.ApproverUID != approver || ref != receipt.Reference {
		return false
	}
	if !a.reviewed(approver) {
		return false
	}
	if strings.HasPrefix(ref, "auto-") && (ref != "auto-"+string(a.Request.GetUID()) || !a.autoEligible()) {
		return false
	}
	digest, err := a.Scope()
	proof, e := decision(a.Request)
	return e == nil && proof == receipt && err == nil && digest == receipt.Scope
}
