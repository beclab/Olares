package frameworkmesh

import (
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	rbac "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The anonymous route is confined to the first-install Wizard HTTP listener.
// The caller validates the installer enrollment and the Helm-owned NodePort.
func WizardObjects(namespace string) []unstructured.Unstructured {
	rule := rules.Wizard()
	name, parent := rule.Route, rule.Listener
	route := routeObjects(parent, name, []any{httpMatch("", rule.PathPrefix, "PathPrefix", "")}, nil)[0]
	auth := object(policyGroup+"/v1alpha1", "AuthorizationPolicy", name, map[string]any{
		"targetRef":                  map[string]any{"group": gatewayGroup, "kind": "HTTPRoute", "name": name},
		"requiredAuthenticationRefs": []any{},
	})
	objects := []unstructured.Unstructured{listener(parent), route, auth}
	for i := range objects {
		objects[i].SetNamespace(namespace)
	}
	return objects
}

// WizardRoleRules is bound only in the first user's namespace. Kubernetes
// permits resourceNames for edits and deletions, but not for create.
func WizardRoleRules() []rbac.PolicyRule {
	var rules []rbac.PolicyRule
	for _, r := range []struct{ group, resource, name string }{
		{policyGroup, "servers", "wizard-http"}, {gatewayGroup, "httproutes", "wizard-browser"}, {policyGroup, "authorizationpolicies", "wizard-browser"},
	} {
		rule := rbac.PolicyRule{APIGroups: []string{r.group}, Resources: []string{r.resource}, Verbs: []string{"create"}}
		rules = append(rules, rule)
		rule.ResourceNames = []string{r.name}
		rule.Verbs = []string{"get", "update", "delete"}
		rules = append(rules, rule)
	}
	return rules
}
