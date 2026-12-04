package mesh

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestAppServiceHTTPIngressCutover(t *testing.T) {
	for _, name := range []string{"cutover and rollback", "unowned overlap", "permissive server", "stale legacy revision", "business port bypass", "invalid webhook source", "missing JWKS dependency", "stale Pod evidence", "stale namespace", "invalid record", "foreign replacement", "modified replacement"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-framework", UID: "framework-uid"}}
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "app-service-0", Namespace: ns.Name, UID: "app-service-pod",
					Labels: map[string]string{
						"tier": "app-service", appServiceAPIEnrollment: "required", "linkerd.io/control-plane-ns": LinkerdNamespace,
					},
					Annotations: map[string]string{LinkerdSkipInboundPortsAnnotation: "8433,8444"},
				},
				Spec: corev1.PodSpec{InitContainers: []corev1.Container{
					{Name: "linkerd-init", Args: []string{"--inbound-ports-to-ignore", "4190,4191,8433,8444"}},
					{Name: LinkerdProxyContainer, RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways),
						Env: []corev1.EnvVar{{Name: LinkerdProxyInboundPolicyEnv, Value: "deny"}}},
				}},
				Status: corev1.PodStatus{
					Conditions:            []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
					InitContainerStatuses: []corev1.ContainerStatus{{Name: LinkerdProxyContainer, Ready: true}},
				},
			}
			server := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "policy.linkerd.io/v1beta3", "kind": "Server",
				"metadata": map[string]any{"name": "app-service-api", "namespace": ns.Name},
				"spec": map[string]any{
					"port": int64(6755), "proxyProtocol": "HTTP/1", "accessPolicy": "deny",
					"podSelector": map[string]any{"matchLabels": map[string]any{"tier": "app-service", appServiceAPIEnrollment: "required"}},
				},
			}}
			legacy := &netv1.NetworkPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "os-system-np", Namespace: ns.Name, UID: "legacy", ResourceVersion: "11"},
				Spec:       netv1.NetworkPolicySpec{Ingress: []netv1.NetworkPolicyIngressRule{{}}},
			}
			jwks := &netv1.NetworkPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "olares-platform-gateway-jwks-ingress", Namespace: ns.Name,
					Labels: map[string]string{security.RouteControlManagedByLabel: security.RouteControlManagedByValue,
						security.RouteControlComponentLabel: security.CallerJWTComponentValue}},
				Spec: netv1.NetworkPolicySpec{Ingress: []netv1.NetworkPolicyIngressRule{{
					From:  []netv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "os-gateway"}}}},
					Ports: []netv1.NetworkPolicyPort{{Port: ptr.To(intstr.FromInt32(8444))}},
				}}},
			}
			plan := egressReadiness{
				AppServiceIngress: &appServiceIngressEvidence{WebhookSources: []string{"192.0.2.1/32"}},
				NamespaceUID:      ns.UID, Pods: map[string]types.UID{pod.Name: pod.UID},
				LegacyHTTPPolicies: map[string]legacyHTTPPolicyRevision{legacy.Name: {UID: legacy.UID, ResourceVersion: legacy.ResourceVersion}},
			}
			config := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: EgressReadinessConfig.Name, Namespace: EgressReadinessConfig.Namespace},
				Data:       map[string]string{},
			}
			switch name {
			case "unowned overlap":
				legacy.Name = "unowned"
			case "permissive server":
				_ = unstructured.SetNestedField(server.Object, "cluster-authenticated", "spec", "accessPolicy")
			case "stale legacy revision":
				legacy.ResourceVersion = "12"
			case "business port bypass":
				pod.Spec.InitContainers[0].Args[1] += ",6755"
			case "invalid webhook source":
				plan.AppServiceIngress.WebhookSources = []string{"10.233.0.0/16"}
			case "missing JWKS dependency":
				jwks.Spec.Ingress = nil
			case "stale Pod evidence":
				pod.UID = "replacement-pod"
			case "stale namespace":
				plan.NamespaceUID = "old-namespace"
			}
			storePlan := func() {
				t.Helper()
				data, err := json.Marshal(plan)
				if err != nil {
					t.Fatal(err)
				}
				config.Data[ns.Name] = string(data)
			}
			storePlan()
			if name == "invalid record" {
				config.Data[ns.Name] = `{"namespaceUID":`
			}
			builder := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(ns, pod, server, legacy, jwks, config)
			replacementKey := client.ObjectKey{Namespace: ns.Name, Name: AppServiceHTTPPolicyName}
			existing := name == "foreign replacement" || name == "modified replacement"
			if existing {
				candidate, err := appServiceHTTPPolicy(ns, *plan.AppServiceIngress)
				if err != nil {
					t.Fatal(err)
				}
				if name == "foreign replacement" {
					candidate.Annotations[HTTPMeshNamespaceUIDAnnotation] = "foreign"
				} else {
					candidate.Spec.Ingress = append(candidate.Spec.Ingress, netv1.NetworkPolicyIngressRule{})
				}
				builder.WithObjects(candidate)
			}
			c := builder.Build()
			scoped, err := ReconcileAppServiceHTTPIngress(ctx, c, c, ns)
			if name != "cutover and rollback" {
				readErr := c.Get(ctx, replacementKey, &netv1.NetworkPolicy{})
				if scoped || err == nil || (existing && readErr != nil) || (!existing && !apierrors.IsNotFound(readErr)) {
					t.Fatalf("unsafe preparation: scoped=%v, error=%v, replacement read=%v", scoped, err, readErr)
				}
				return
			}
			if scoped || err != nil {
				t.Fatalf("preparation should not narrow legacy rules: %v, %v", scoped, err)
			}
			var replacement netv1.NetworkPolicy
			if err := c.Get(ctx, replacementKey, &replacement); err != nil {
				t.Fatal(err)
			}
			rules := replacement.Spec.Ingress
			if len(rules) != 2 || rules[0].Ports[0].Port.IntVal != 4143 || rules[1].Ports[0].Port.IntVal != 8433 ||
				len(replacement.Spec.Egress) != 0 {
				t.Fatalf("legacy business traffic or egress leaked into replacement: %+v", replacement.Spec)
			}
			if scoped, err := ReconcileAppServiceHTTPIngress(ctx, c, c, ns); scoped || err != nil {
				t.Fatalf("API observation was mistaken for dataplane proof: %v, %v", scoped, err)
			}
			replacement.UID = "validated-transport"
			if err := c.Update(ctx, &replacement); err != nil {
				t.Fatal(err)
			}
			plan.ReplacementPolicyUID = replacement.UID
			storePlan()
			if err := c.Update(ctx, config); err != nil {
				t.Fatal(err)
			}
			if scoped, err := ReconcileAppServiceHTTPIngress(ctx, c, c, ns); !scoped || err != nil {
				t.Fatalf("attested policy cannot cut over: %v, %v", scoped, err)
			}
			ExcludeAppServiceHTTPPods(legacy)
			selected, err := metav1.LabelSelectorAsSelector(&legacy.Spec.PodSelector)
			if err != nil || selected.Matches(labels.Set(pod.Labels)) || !selected.Matches(labels.Set{"tier": "unrelated"}) {
				t.Fatalf("legacy selector does not preserve unrelated targets: %s (%v)", selected, err)
			}
			if err := c.Update(ctx, legacy); err != nil {
				t.Fatal(err)
			}
			if scoped, err := ReconcileAppServiceHTTPIngress(ctx, c, c, ns); !scoped || err != nil {
				t.Fatalf("narrowed legacy policy is not idempotent: %v, %v", scoped, err)
			}
			if err := c.Delete(ctx, config); err != nil {
				t.Fatal(err)
			}
			if scoped, err := ReconcileAppServiceHTTPIngress(ctx, c, c, ns); scoped || err != nil {
				t.Fatalf("rollback failed to resume the old writer: %v, %v", scoped, err)
			}
			if err := c.Get(ctx, replacementKey, &replacement); err != nil {
				t.Fatalf("rollback removed the replacement before legacy restoration: %v", err)
			}
		})
	}
}
