package access

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	reg "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
)

// ApplicationNamespace excludes the platform and per-user system namespaces.
// It only narrows a verified mesh handoff and cannot establish ownership.
func ApplicationNamespace(ns string) bool {
	return ns != "" && !strings.HasPrefix(ns, "os-") && !strings.HasPrefix(ns, "user-")
}

// AccessRegistration is installed only after provisioning the access namespace,
// writer identities and namespace handoffs. Match conditions are mandatory.
// Never downgrade to Ignore or rely on a caller-controlled object selector.
func AccessRegistration(ca []byte, fences map[string]Fence) (*reg.ValidatingWebhookConfiguration, error) {
	if len(ca) == 0 {
		return nil, fmt.Errorf("missing access admission CA")
	}
	validate := func(name, group, version string, resources []string) reg.ValidatingWebhook {
		rule := reg.Rule{APIGroups: []string{group}, APIVersions: []string{version}, Resources: resources, Scope: ptr.To(reg.NamespacedScope)}
		return reg.ValidatingWebhook{Name: name + "." + Group, AdmissionReviewVersions: []string{"v1"},
			ClientConfig: reg.WebhookClientConfig{CABundle: ca, Service: &reg.ServiceReference{Name: "app-admission", Namespace: "os-framework", Path: ptr.To("/app-service/v1/access/validate"), Port: ptr.To(int32(8433))}},
			Rules:        []reg.RuleWithOperations{{Operations: []reg.OperationType{reg.Create, reg.Update, reg.Delete}, Rule: rule}},
			MatchPolicy:  ptr.To(reg.Exact), FailurePolicy: ptr.To(reg.Fail), SideEffects: ptr.To(reg.SideEffectClassNone), TimeoutSeconds: ptr.To(int32(5))}
	}
	objects := validate("objects", Group, Version, []string{"appcapabilitysets", "appcapabilitysets/status", "appaccessrequests", "appaccessrequests/status", "appaccesspolicies", "appaccesspolicies/status"})
	result := &reg.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: GuardName}, Webhooks: []reg.ValidatingWebhook{objects}}
	var managed, mesh, entry, spaces, applications []string
	for ns, f := range fences {
		if ns == Namespace || len(validation.IsDNS1123Label(ns)) != 0 || f.UID == "" {
			return nil, fmt.Errorf("invalid access fence")
		}
		if len(f.EntryRoutes) > 0 {
			if !f.Mesh || f.EntryWriterUID == "" {
				return nil, fmt.Errorf("incomplete Entry handoff")
			}
			entry = append(entry, ns)
		}
		managed = append(managed, ns)
		if strings.HasPrefix(ns, "user-space-") {
			spaces = append(spaces, ns)
		}
		if f.Mesh {
			mesh = append(mesh, ns)
			if ApplicationNamespace(ns) {
				applications = append(applications, ns)
			}
		}
	}
	add := func(names []string, w reg.ValidatingWebhook) {
		if len(names) == 0 {
			return
		}
		slices.Sort(names)
		w.NamespaceSelector = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: core.LabelMetadataName, Operator: metav1.LabelSelectorOpIn, Values: names}}}
		result.Webhooks = append(result.Webhooks, w)
	}
	// NetworkPolicy writes are already fenced by the bootstrap admission
	// policy, including authenticated Helm upgrades and hook deletions.
	pods := validate("workloads", "", "v1", []string{"pods", "pods/ephemeralcontainers", "serviceaccounts/token"})
	pods.Rules[0].Operations = []reg.OperationType{reg.Create, reg.Update}
	controllers := validate("controllers", "apps", "v1", []string{"deployments", "replicasets", "statefulsets", "daemonsets"})
	controllers.Rules[0].Operations = []reg.OperationType{reg.Update}
	pods.Rules = append(pods.Rules, controllers.Rules...)
	add(managed, pods)
	add(mesh, validate("mesh", "policy.linkerd.io", "*", []string{"servers", "serverauthorizations", "meshtlsauthentications", "authorizationpolicies"}))
	add(applications, validate("entrance", "policy.linkerd.io", "*", []string{"networkauthentications"}))
	add(mesh, validate("routes", "gateway.networking.k8s.io", "*", []string{"httproutes", "grpcroutes"}))
	// User spaces can host the initial Wizard before a general mesh handoff.
	// Only intercept the executor's named mutations, never tenant Helm releases.
	wizard := validate("wizard", "", "v1", []string{"services"})
	wizard.MatchConditions = []reg.MatchCondition{
		{Name: "executor", Expression: "request.userInfo.username == 'system:serviceaccount:" + Namespace + ":" + Executor + "'"},
		{Name: "reserved", Expression: "request.resource.resource in ['services','deployments'] ? request.name == 'wizard' : request.name in ['wizard-entry','wizard-entry-index']"},
	}
	wizard.Rules[0].Operations = []reg.OperationType{reg.Update}
	remove := func(group string, resources ...string) {
		rule := validate("wizard", group, "*", resources).Rules[0]
		rule.Operations = []reg.OperationType{reg.Delete}
		wizard.Rules = append(wizard.Rules, rule)
	}
	remove("apps", "deployments")
	remove("networking.k8s.io", "networkpolicies")
	remove("policy.linkerd.io", "servers", "networkauthentications", "authorizationpolicies")
	remove("gateway.networking.k8s.io", "httproutes")
	add(spaces, wizard)
	add(entry, validate("entry", "gateway.envoyproxy.io", "*", []string{"securitypolicies"}))
	return result, nil
}

const GuardCAKey = Group + "/admission-ca"

var ErrGuardDrift = errors.New("access admission configuration drift")

// Registration is the API-server representation shared by the installer
// and every consumer. Pin the CA independently of individual hook entries.
func (a Authority) Registration(ca []byte, uid types.UID, digest string) (*reg.ValidatingWebhookConfiguration, error) {
	g, err := AccessRegistration(ca, a.Fences)
	if err != nil {
		return nil, err
	}
	for i := range g.Webhooks {
		w := &g.Webhooks[i]
		w.ObjectSelector = &metav1.LabelSelector{}
		if w.NamespaceSelector == nil {
			w.NamespaceSelector = &metav1.LabelSelector{}
		}
	}
	g.Annotations = a.Pins(uid, digest)
	g.Annotations[GuardCAKey] = fmt.Sprintf("%x", sha256.Sum256(ca))
	return g, nil
}

// Only the registration owner can repair drift. Do not require a healthy
// webhook to repair it, or accept a foreign installation or writer.
func CheckGuardOwner(g *reg.ValidatingWebhookConfiguration, pins map[string]string) error {
	if g == nil || g.Name != GuardName || g.DeletionTimestamp != nil {
		return fmt.Errorf("unavailable access guard")
	}
	for key, v := range pins {
		if v == "" || g.Annotations[key] != v {
			return fmt.Errorf("unbound access guard: %s", key)
		}
	}
	return nil
}

func (a Authority) checkGuard(g *reg.ValidatingWebhookConfiguration, uid types.UID, digest string) error {
	if err := CheckGuardOwner(g, a.Pins(uid, digest)); err != nil {
		return err
	}
	if len(g.Webhooks) == 0 {
		return ErrGuardDrift
	}
	want, err := a.Registration(g.Webhooks[0].ClientConfig.CABundle, uid, digest)
	if err != nil || g.Annotations[GuardCAKey] != want.Annotations[GuardCAKey] || !reflect.DeepEqual(g.Webhooks, want.Webhooks) {
		return ErrGuardDrift
	}
	return nil
}
