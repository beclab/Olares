package access

import (
	"fmt"
	"slices"
	"strings"

	admission "k8s.io/api/admission/v1"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Each writer uses a separate ServiceAccount in the protected namespace.
// RBAC cannot distinguish a system policy from an issued instance policy.
const (
	Registrar = "access-registrar"
	Executor  = "olares-traffic-policy-controller"
)

// WriterRoles matches the namespaced write roles in the controller chart.
func WriterRoles() []rbac.Role {
	role := func(name string, rules ...rbac.PolicyRule) rbac.Role {
		return rbac.Role{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: Namespace}, Rules: rules}
	}
	write := func(resource string, verbs ...string) rbac.PolicyRule {
		return rbac.PolicyRule{APIGroups: []string{Group}, Resources: []string{resource}, Verbs: verbs}
	}
	return []rbac.Role{
		role(Registrar, write("appaccessrequests", "create")),
		role(Executor, write("appaccessrequests/status", "update"),
			write("appaccesspolicies", "create", "update"),
			write("appcapabilitysets/status", "update"), write("appaccesspolicies/status", "update")),
	}
}

func administrator(req admission.AdmissionRequest) bool {
	user := req.UserInfo
	return user.Username != "" && !strings.HasPrefix(user.Username, "system:serviceaccount:") &&
		slices.Contains(user.Groups, "system:masters")
}

// WriterGuard maps trusted service account names to their enrolled UIDs.
// Admission must separately check release contents and cross-object bindings.
type WriterGuard map[string]types.UID

func (g WriterGuard) Check(req admission.AdmissionRequest) error {
	if req.Namespace != Namespace || req.Resource.Group != Group || req.Resource.Version != Version || (req.Operation != admission.Create && req.Operation != admission.Update) {
		return fmt.Errorf("unsupported access mutation")
	}
	var obj unstructured.Unstructured
	if err := obj.UnmarshalJSON(req.Object.Raw); err != nil {
		return fmt.Errorf("invalid access object: %w", err)
	}
	if obj.GetNamespace() != Namespace || obj.GetAPIVersion() != Group+"/"+Version || obj.GetDeletionTimestamp() != nil {
		return fmt.Errorf("invalid access envelope")
	}
	var actor string
	var system bool
	switch req.Resource.Resource + "/" + req.SubResource {
	case "appcapabilitysets/":
		system = obj.GetKind() == "AppCapabilitySet"
	case "appcapabilitysets/status":
		if req.Operation == admission.Update && obj.GetKind() == "AppCapabilitySet" {
			actor = Executor
		}
	case "appaccessrequests/":
		if req.Operation == admission.Create && obj.GetKind() == "AppAccessRequest" {
			actor = Registrar
		}
	case "appaccessrequests/status":
		if req.Operation == admission.Update && obj.GetKind() == "AppAccessRequest" {
			// Only the decision may be reviewed manually. Authority.Admit
			// checks the exact transition, mode and receipt.
			if administrator(req) {
				return nil
			}
			actor = Executor
		}
	case "appaccesspolicies/status":
		if req.Operation == admission.Update && obj.GetKind() == "AppAccessPolicy" {
			actor = Executor
		}
	case "appaccesspolicies/":
		_, hasSystem, _ := unstructured.NestedMap(obj.Object, "spec", "system")
		ref, _, _ := unstructured.NestedString(obj.Object, "spec", "requestRef")
		if obj.GetKind() == "AppAccessPolicy" && hasSystem != (ref != "") {
			system = hasSystem
			if !system {
				actor = Executor
			}
		}
	}
	// The enrolled executor can only create exact built-ins. Administrative
	// changes (including revocation) still require the native administrator.
	if req.SubResource == "" && req.Operation == admission.Create {
		if _, found := obj.Object["status"]; found {
			return fmt.Errorf("status requires the status subresource")
		}
	}
	if system {
		if administrator(req) {
			return nil
		}
		if req.Operation != admission.Create || !matchesBuiltin(&obj) {
			return fmt.Errorf("system grants require a platform administrator")
		}
		actor = Executor
	}
	if actor == "" || g[actor] == "" || string(g[actor]) != req.UserInfo.UID || req.UserInfo.Username != "system:serviceaccount:"+Namespace+":"+actor {
		return fmt.Errorf("access writer is not enrolled for this operation")
	}
	return nil
}
