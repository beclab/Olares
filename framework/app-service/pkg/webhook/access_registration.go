package webhook

import (
	"fmt"
	"k8s.io/apimachinery/pkg/util/validation"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	reg "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

// AccessRegistration is installed only after provisioning the access namespace,
// writer identities and namespace handoffs. Match conditions are mandatory.
// Never downgrade to Ignore or rely on a caller-controlled object selector.
func AccessRegistration(ca []byte, fences map[string]access.Fence) (*reg.ValidatingWebhookConfiguration, error) {
	if len(ca) == 0 {
		return nil, fmt.Errorf("missing access admission CA")
	}
	validate := func(name, group, version string, resources []string) reg.ValidatingWebhook {
		rule := reg.Rule{APIGroups: []string{group}, APIVersions: []string{version}, Resources: resources, Scope: ptr.To(reg.NamespacedScope)}
		return reg.ValidatingWebhook{Name: name + "." + access.Group, AdmissionReviewVersions: []string{"v1"},
			ClientConfig: reg.WebhookClientConfig{CABundle: ca, Service: &reg.ServiceReference{Name: webhookServiceName, Namespace: webhookServiceNamespace, Path: ptr.To("/app-service/v1/access/validate"), Port: ptr.To(int32(8433))}},
			Rules:        []reg.RuleWithOperations{{Operations: []reg.OperationType{reg.Create, reg.Update, reg.Delete}, Rule: rule}},
			MatchPolicy:  ptr.To(reg.Exact), FailurePolicy: ptr.To(reg.Fail), SideEffects: ptr.To(reg.SideEffectClassNone), TimeoutSeconds: ptr.To(int32(5))}
	}
	objects := validate("objects", access.Group, access.Version, []string{"appcapabilitysets", "appcapabilitysets/status", "appaccessrequests", "appaccessrequests/status", "appaccesspolicies", "appaccesspolicies/status"})
	result := &reg.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "access-guard"}, Webhooks: []reg.ValidatingWebhook{objects}}
	var managed, mesh, entry []string
	for ns, f := range fences {
		if ns == access.Namespace || len(validation.IsDNS1123Label(ns)) != 0 || f.UID == "" {
			return nil, fmt.Errorf("invalid access fence")
		}
		if len(f.EntryRoutes) > 0 {
			if !f.Mesh || f.EntryWriterUID == "" {
				return nil, fmt.Errorf("incomplete Entry handoff")
			}
			entry = append(entry, ns)
		}
		managed = append(managed, ns)
		if f.Mesh {
			mesh = append(mesh, ns)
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
	controllers := validate("controllers", "apps", "v1", []string{"deployments", "replicasets", "statefulsets"})
	controllers.Rules[0].Operations = []reg.OperationType{reg.Update}
	pods.Rules = append(pods.Rules, controllers.Rules...)
	add(managed, pods)
	add(mesh, validate("mesh", "policy.linkerd.io", "*", []string{"servers", "serverauthorizations", "meshtlsauthentications", "authorizationpolicies"}))
	add(mesh, validate("routes", "gateway.networking.k8s.io", "*", []string{"httproutes", "grpcroutes"}))
	add(entry, validate("entry", "gateway.envoyproxy.io", "*", []string{"securitypolicies"}))
	return result, nil
}
