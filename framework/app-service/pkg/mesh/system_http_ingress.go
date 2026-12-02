package mesh

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	AppServiceHTTPPolicyName = "olares-app-service-http-mesh"
	appServiceAPIEnrollment  = "traffic.olares.io/app-service-api-mtls"
)

type appServiceIngressEvidence struct {
	WebhookSources []string `json:"webhookSources"`
}

func appServiceHTTPPolicy(ns *corev1.Namespace, evidence appServiceIngressEvidence) (*netv1.NetworkPolicy, error) {
	policy := security.HTTPMeshNetworkPolicy(ns.Name)
	policy.Name = AppServiceHTTPPolicyName
	policy.Annotations = map[string]string{HTTPMeshNamespaceUIDAnnotation: string(ns.UID)}
	policy.Spec.PodSelector.MatchLabels = map[string]string{appServiceAPIEnrollment: "required"}
	seen := map[netip.Prefix]bool{}
	var webhook []netv1.NetworkPolicyPeer
	for _, cidr := range evidence.WebhookSources {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil || prefix.Bits() != prefix.Addr().BitLen() || !prefix.Addr().IsGlobalUnicast() {
			return nil, fmt.Errorf("App Service Webhook sources must be individual node addresses")
		}
		if seen[prefix] {
			continue
		}
		seen[prefix] = true
		webhook = append(webhook, netv1.NetworkPolicyPeer{IPBlock: &netv1.IPBlock{CIDR: prefix.String()}})
	}
	if len(webhook) == 0 {
		return nil, fmt.Errorf("App Service ingress requires attested API server sources")
	}
	policy.Spec.Ingress = append(policy.Spec.Ingress, netv1.NetworkPolicyIngressRule{
		From: webhook, Ports: []netv1.NetworkPolicyPort{{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(8433))}},
	})
	return &policy, nil
}

// ExcludeAppServiceHTTPPods preserves legacy ingress for unrelated workloads.
func ExcludeAppServiceHTTPPods(np *netv1.NetworkPolicy) {
	if len(np.Spec.Ingress) == 0 || security.NetworkPolicyIsolatesEgress(np) {
		return
	}
	np.Spec.PodSelector.MatchExpressions = append(np.Spec.PodSelector.MatchExpressions, metav1.LabelSelectorRequirement{
		Key: appServiceAPIEnrollment, Operator: metav1.LabelSelectorOpNotIn, Values: []string{"required"},
	})
}

func appServiceLegacyIngress(np *netv1.NetworkPolicy) bool {
	if security.NetworkPolicyIsolatesEgress(np) {
		return false
	}
	switch np.Name {
	case "os-system-np", "system-provider-np", "system-middleware-np",
		"olares-namespace-os-system-ingress", "olares-namespace-system-provider-ingress", "olares-namespace-system-middleware-ingress":
		return true
	}
	return security.IsTrafficGroupManagedNP(np)
}

func verifyAppServicePolicyOverlap(policies []netv1.NetworkPolicy, pods []corev1.Pod, plan egressReadiness) error {
	jwks := false
	for _, np := range policies {
		if np.Name == AppServiceHTTPPolicyName || len(np.Spec.Ingress) == 0 {
			continue
		}
		selector, err := metav1.LabelSelectorAsSelector(&np.Spec.PodSelector)
		if err != nil {
			return fmt.Errorf("inspect App Service ingress policy %s: %w", np.Name, err)
		}
		selected := false
		for _, pod := range pods {
			selected = selected || selector.Matches(labels.Set(pod.Labels))
		}
		if !selected {
			continue
		}
		if security.IsMarketAppServiceIngress(&np) || security.IsSystemServerAppServiceIngress(&np) {
			continue
		}
		if security.IsCallerJWTManagedNP(&np) && np.Name == "olares-platform-gateway-jwks-ingress" {
			for _, rule := range np.Spec.Ingress {
				if len(rule.Ports) != 1 || rule.Ports[0].Port == nil ||
					rule.Ports[0].Port.Type != intstr.Int || rule.Ports[0].Port.IntVal != 8444 ||
					rule.Ports[0].EndPort != nil || len(rule.From) == 0 {
					return fmt.Errorf("JWKS NetworkPolicy must allow only its dedicated port from selected peers")
				}
			}
			jwks = true
			continue
		}
		revision := legacyHTTPPolicyRevision{UID: np.UID, ResourceVersion: np.ResourceVersion}
		if !appServiceLegacyIngress(&np) || revision.UID == "" || revision.ResourceVersion == "" || plan.LegacyHTTPPolicies[np.Name] != revision {
			return fmt.Errorf("NetworkPolicy %s has unverified ingress for App Service", np.Name)
		}
	}
	if !jwks {
		return fmt.Errorf("App Service ingress requires the dedicated JWKS NetworkPolicy")
	}
	return nil
}

// ReconcileAppServiceHTTPIngress is the system cohort for the existing strict
// App Service listener. The original controller retains ownership of legacy
// ingress and restores it when platform evidence is withdrawn.
func ReconcileAppServiceHTTPIngress(ctx context.Context, c client.Client, r client.Reader, ns *corev1.Namespace) (bool, error) {
	if ns.Name != EgressReadinessConfig.Namespace || ns.UID == "" || !ns.DeletionTimestamp.IsZero() {
		return false, nil
	}
	var record corev1.ConfigMap
	if err := r.Get(ctx, EgressReadinessConfig, &record); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	raw := record.Data[ns.Name]
	if raw == "" {
		return false, nil
	}
	var plan egressReadiness
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return false, fmt.Errorf("decode App Service ingress evidence: %w", err)
	}
	if plan.AppServiceIngress == nil {
		return false, nil
	}
	if plan.NamespaceUID != ns.UID {
		return false, fmt.Errorf("App Service ingress evidence belongs to a different namespace UID")
	}
	desired, err := appServiceHTTPPolicy(ns, *plan.AppServiceIngress)
	if err != nil {
		return false, err
	}
	var current netv1.NetworkPolicy
	err = r.Get(ctx, client.ObjectKeyFromObject(desired), &current)
	if err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}
	exists := err == nil
	if exists && (current.Annotations[HTTPMeshNamespaceUIDAnnotation] != string(ns.UID) ||
		current.Labels[security.RouteControlManagedByLabel] != security.RouteControlManagedByValue ||
		!current.DeletionTimestamp.IsZero()) {
		return false, fmt.Errorf("unexpected ownership of %s", AppServiceHTTPPolicyName)
	}
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(ns.Name), client.MatchingLabels{"tier": "app-service"}); err != nil {
		return false, err
	}
	if len(pods.Items) == 0 || len(pods.Items) != len(plan.Pods) {
		return false, fmt.Errorf("App Service ingress evidence must cover all App Service Pods")
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		proxy := LinkerdProxy(pod)
		ready := slices.ContainsFunc(pod.Status.Conditions, func(c corev1.PodCondition) bool {
			return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
		})
		interception := pod.DeepCopy()
		delete(interception.Annotations, LinkerdSkipInboundPortsAnnotation)
		if pod.UID == "" || pod.UID != plan.Pods[pod.Name] || !pod.DeletionTimestamp.IsZero() || !ready ||
			pod.Labels[appServiceAPIEnrollment] != "required" || pod.Labels["linkerd.io/control-plane-ns"] != LinkerdNamespace ||
			pod.Annotations[LinkerdSkipInboundPortsAnnotation] != "8433,8444" || CheckHTTPMeshInterception(interception) != nil ||
			!hasHTTPMeshInit(pod, "8433", "8444") || proxy == nil || ptr.Deref(proxy.RestartPolicy, "") != corev1.ContainerRestartPolicyAlways ||
			!LinkerdProxyReady(pod) || !ProxyHasInboundPolicy(pod, "deny") {
			return false, fmt.Errorf("App Service Pod %s lacks the attested strict API interception", pod.Name)
		}
	}
	if err := verifyAppServiceHTTPServer(ctx, r, ns.Name); err != nil {
		return false, err
	}
	for _, auth := range plan.Authorizations {
		if err := checkEgressAuthorization(ctx, r, auth); err != nil {
			return false, err
		}
	}
	var policies netv1.NetworkPolicyList
	if err := r.List(ctx, &policies, client.InNamespace(ns.Name)); err != nil {
		return false, err
	}
	if err := verifyAppServicePolicyOverlap(policies.Items, pods.Items, plan); err != nil {
		return false, err
	}
	if !exists {
		return false, c.Create(ctx, desired)
	}
	if !apiequality.Semantic.DeepEqual(current.Spec, desired.Spec) {
		return false, fmt.Errorf("App Service ingress replacement differs from the attested configuration")
	}
	if plan.ReplacementPolicyUID == "" {
		return false, nil
	}
	if current.UID != plan.ReplacementPolicyUID {
		return false, fmt.Errorf("App Service ingress replacement no longer matches the attested UID")
	}
	return true, nil
}

// The Server overrides the proxy default for this port.
func verifyAppServiceHTTPServer(ctx context.Context, r client.Reader, namespace string) error {
	var server unstructured.Unstructured
	server.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"})
	if err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: "app-service-api"}, &server); err != nil {
		return fmt.Errorf("read strict App Service Server: %w", err)
	}
	port, _, _ := unstructured.NestedInt64(server.Object, "spec", "port")
	access, _, _ := unstructured.NestedString(server.Object, "spec", "accessPolicy")
	protocol, _, _ := unstructured.NestedString(server.Object, "spec", "proxyProtocol")
	selector, _, _ := unstructured.NestedMap(server.Object, "spec", "podSelector")
	expected := map[string]any{"matchLabels": map[string]any{"tier": "app-service", appServiceAPIEnrollment: "required"}}
	if port != 6755 || access != "deny" || protocol != "HTTP/1" ||
		!apiequality.Semantic.DeepEqual(selector, expected) || !server.GetDeletionTimestamp().IsZero() {
		return fmt.Errorf("App Service API Server must enforce the strict HTTP policy on port 6755")
	}
	return nil
}
