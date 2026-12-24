package network

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	admission "k8s.io/api/admissionregistration/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	meshGuard   = "olares-mesh-transport"
	wizardGuard = "olares-wizard-entry"
)

// Helm and cluster administrators own the CEL rules. Check the installation,
// enforcement mode and minimum coverage independently of rule text and order.
func (e *executor) checkGuard(ctx context.Context, name string) error {
	api := e.kube.AdmissionregistrationV1()
	p, err := api.ValidatingAdmissionPolicies().Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	b, err := api.ValidatingAdmissionPolicyBindings().Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if b.Name != name || b.DeletionTimestamp != nil || b.Spec.PolicyName != name ||
		b.Spec.MatchResources != nil || b.Spec.ParamRef != nil ||
		!slices.Equal(b.Spec.ValidationActions, []admission.ValidationAction{admission.Deny}) {
		return fmt.Errorf("invalid admission binding %s", name)
	}
	if p.Name != name {
		return fmt.Errorf("unexpected policy for admission guard %s", name)
	}
	if err := e.validateGuard(p); err != nil {
		return fmt.Errorf("invalid admission guard %s: %w", name, err)
	}
	return nil
}

func (id Identity) validateGuard(p *admission.ValidatingAdmissionPolicy) error {
	s := &p.Spec
	m := s.MatchConstraints
	if p.DeletionTimestamp != nil || id.Installation == "" || p.Annotations[InstallationKey] != string(id.Installation) {
		return errors.New("stale installation")
	}
	if s.FailurePolicy == nil || *s.FailurePolicy != admission.Fail || s.ParamKind != nil || len(s.Validations) == 0 {
		return errors.New("expected unconditional fail-closed validation")
	}
	if m == nil || len(m.ExcludeResourceRules) != 0 || len(s.MatchConditions) != 0 || !emptySelector(m.ObjectSelector) ||
		(p.Name != wizardGuard && !emptySelector(m.NamespaceSelector)) {
		return errors.New("restricted match scope")
	}
	for i, v := range s.Validations {
		if constantPredicate(v.Expression) {
			return fmt.Errorf("empty or constant validation at index %d", i)
		}
	}

	var covered bool
	switch p.Name {
	case meshGuard:
		if !slices.ContainsFunc(s.Variables, func(v admission.Variable) bool {
			return v.Name == "required" && !constantPredicate(v.Expression)
		}) {
			return errors.New("missing mesh enrollment predicate")
		}
		covered = covers(m, "", "v1", "pods", "pods/ephemeralcontainers")
	case Guard:
		if !id.boundActors(s) || !literal(s, "installationUID", string(id.Installation)) {
			return errors.New("network writer identity mismatch")
		}
		covered = covers(m, "networking.k8s.io", "v1", "networkpolicies") &&
			coversOperation(m, "networking.k8s.io", "v1", "networkpolicies", admission.Delete)
	case wizardGuard:
		ns := m.NamespaceSelector
		if !id.boundActors(s) || id.WizardNamespace == "" || ns == nil || len(ns.MatchExpressions) != 0 ||
			len(ns.MatchLabels) != 1 || ns.MatchLabels["kubernetes.io/metadata.name"] != id.WizardNamespace {
			return errors.New("wizard identity or tenant mismatch")
		}
		covered = covers(m, "", "v1", "services", "pods") &&
			covers(m, "apps", "v1", "deployments", "replicasets") &&
			covers(m, "policy.linkerd.io", "*", "servers", "serverauthorizations", "networkauthentications", "meshtlsauthentications", "authorizationpolicies", "httproutes") &&
			covers(m, "gateway.networking.k8s.io", "*", "httproutes", "grpcroutes")
	default:
		return errors.New("unknown policy")
	}
	if !covered {
		return errors.New("incomplete resource or operation coverage")
	}
	return nil
}

// Keep Helm identity inputs separate from the predicates that consume them.
func (id Identity) boundActors(s *admission.ValidatingAdmissionPolicySpec) bool {
	return literal(s, "executorName", "system:serviceaccount:"+ControlNamespace+":"+Executor) &&
		literal(s, "executorUID", string(id.Account)) && literal(s, "installerID", id.HelmInstaller)
}

func literal(s *admission.ValidatingAdmissionPolicySpec, name, value string) bool {
	return value != "" && slices.ContainsFunc(s.Variables, func(v admission.Variable) bool {
		if v.Name != name {
			return false
		}
		expr := strings.TrimSpace(v.Expression)
		return expr == "'"+value+"'" || expr == `"`+value+`"`
	})
}

// Catch accidentally disabled rules. The API server compiles and evaluates CEL.
func constantPredicate(expr string) bool {
	switch strings.Trim(expr, " \n\t\r()") {
	case "", "true", "false":
		return true
	}
	return false
}

func emptySelector(s *meta.LabelSelector) bool {
	return s == nil || len(s.MatchLabels)+len(s.MatchExpressions) == 0
}

func covers(m *admission.MatchResources, group, version string, resources ...string) bool {
	for _, resource := range resources {
		if !coversOperation(m, group, version, resource, admission.Create) ||
			!coversOperation(m, group, version, resource, admission.Update) {
			return false
		}
	}
	return true
}

func coversOperation(m *admission.MatchResources, group, version, resource string, op admission.OperationType) bool {
	return slices.ContainsFunc(m.ResourceRules, func(r admission.NamedRuleWithOperations) bool {
		return len(r.ResourceNames) == 0 && (r.Scope == nil || *r.Scope == admission.AllScopes || *r.Scope == admission.NamespacedScope) &&
			slices.Contains(r.APIGroups, group) && slices.Contains(r.APIVersions, version) &&
			slices.Contains(r.Resources, resource) && slices.Contains(r.Operations, op)
	})
}
