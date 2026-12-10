package callerjwt

import (
	"context"
	"fmt"
	"maps"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	kfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func testSchemeWithNetworking(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := testScheme(t)
	if err := networkingv1.AddToScheme(s); err != nil {
		t.Fatalf("add networking scheme: %v", err)
	}
	return s
}

func TestReconcileJWKSIngressNP_AC_NP_1(t *testing.T) {
	scheme := testSchemeWithNetworking(t)
	ring, err := NewKeyRingForTest(false)
	if err != nil {
		t.Fatalf("NewKeyRingForTest: %v", err)
	}
	issuer, err := NewIssuer(ring)
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}

	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	kube := kfake.NewSimpleClientset()
	r := &IssuerReconciler{Client: c, Scheme: scheme, checkIngress: func(ctx context.Context) error {
		ok, err := observation.JWKSIngressReady(ctx, kube)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("policy not verified")
		}
		return nil
	}}
	r.issuer.Store(issuer)
	if err := r.reconcileJWKSIngressNP(context.Background()); err == nil {
		t.Fatal("issuer accepted missing transport")
	}
	want := catalog.JWKSIngress()
	if _, err := kube.NetworkingV1().NetworkPolicies(want.Namespace).Create(t.Context(), want, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := c.Create(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileJWKSSurface(context.Background()); err != nil {
		t.Fatalf("reconcileJWKSSurface: %v", err)
	}

	svc := &corev1.Service{}
	if err := c.Get(context.Background(), types.NamespacedName{
		Namespace: JWKSServiceNamespace,
		Name:      JWKSServiceName,
	}, svc); err != nil {
		t.Fatalf("get JWKS service: %v", err)
	}

	np := &networkingv1.NetworkPolicy{}
	if err := c.Get(context.Background(), types.NamespacedName{
		Namespace: JWKSServiceNamespace,
		Name:      catalog.Prefix + JWKSIngressNPName,
	}, np); err != nil {
		t.Fatalf("get JWKS NetworkPolicy: %v", err)
	}
	if np.Labels[managedByLabel] != catalog.Owner {
		t.Fatalf("managed-by = %q, want %q", np.Labels[managedByLabel], catalog.Owner)
	}
	if np.Labels[managedByComponentLabel] != JWKSIngressNPComponentValue {
		t.Fatalf("component = %q, want %q", np.Labels[managedByComponentLabel], JWKSIngressNPComponentValue)
	}
	if got := np.Spec.PodSelector.MatchLabels[jwksAppServiceSelectorKey]; got != jwksAppServiceSelectorValue {
		t.Fatalf("podSelector = %q, want %q", got, jwksAppServiceSelectorValue)
	}
	if len(np.Spec.Ingress) != 1 {
		t.Fatalf("ingress rules = %d, want 1", len(np.Spec.Ingress))
	}
	rule := np.Spec.Ingress[0]
	if len(rule.From) != 1 || rule.From[0].NamespaceSelector == nil {
		t.Fatalf("from = %#v", rule.From)
	}
	if got := rule.From[0].NamespaceSelector.MatchLabels[corev1.LabelMetadataName]; got != JWKSIngressNPFromNamespace {
		t.Fatalf("from ns = %q, want %q", got, JWKSIngressNPFromNamespace)
	}
	if len(rule.Ports) != 1 || rule.Ports[0].Port == nil {
		t.Fatalf("ports = %#v", rule.Ports)
	}
	wantPort := intstr.FromString("jwks")
	if *rule.Ports[0].Port != wantPort {
		t.Fatalf("port = %v, want %v", *rule.Ports[0].Port, wantPort)
	}

	// Idempotent update path.
	if err := r.reconcileJWKSIngressNP(context.Background()); err != nil {
		t.Fatalf("reconcileJWKSIngressNP second pass: %v", err)
	}
}

func TestDesiredJWKSIngressNPShape(t *testing.T) {
	np := catalog.JWKSIngress()
	if np.Name != catalog.Prefix+JWKSIngressNPName || np.Namespace != JWKSServiceNamespace {
		t.Fatalf("meta = %s/%s", np.Namespace, np.Name)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress {
		t.Fatalf("policyTypes = %#v", np.Spec.PolicyTypes)
	}
}

func TestJWKSPoliciesAllowOnlyMeshedAppGatewayOnBackendPort(t *testing.T) {
	t.Setenv(jwksListenEnv, "")
	for _, policy := range catalog.Static("os-gateway") {
		if policy.Name == "olares-platform-gateway-jwks-egress" {
			t.Fatal("JWKS unexpectedly isolated gateway egress")
		}
	}
	ingress := catalog.JWKSIngress()
	if ingress.Namespace != JWKSServiceNamespace || ingress.Labels[catalog.OwnerLabel] != catalog.Owner ||
		!maps.Equal(ingress.Spec.PodSelector.MatchLabels, map[string]string{jwksAppServiceSelectorKey: jwksAppServiceSelectorValue}) ||
		len(ingress.Spec.Ingress) != 1 || len(ingress.Spec.Ingress[0].From) != 1 || len(ingress.Spec.Ingress[0].Ports) != 1 {
		t.Fatalf("unexpected JWKS receiver: %+v", ingress)
	}
	rule := ingress.Spec.Ingress[0]
	src, port := rule.From[0], rule.Ports[0]
	portName, targetPort := JWKSListenPort()
	if src.NamespaceSelector == nil || !maps.Equal(src.NamespaceSelector.MatchLabels, map[string]string{corev1.LabelMetadataName: JWKSIngressNPFromNamespace}) ||
		src.PodSelector == nil || port.Protocol == nil || *port.Protocol != corev1.ProtocolTCP ||
		port.Port == nil || *port.Port != intstr.FromString(portName) || targetPort != 8444 {
		t.Fatal("JWKS receiver does not enforce its gateway namespace and TLS listener")
	}
	selector, err := metav1.LabelSelectorAsSelector(src.PodSelector)
	if err != nil {
		t.Fatal(err)
	}
	gateway := labels.Set{
		"gateway.envoyproxy.io/owning-gateway-name":      "app-gateway",
		"gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway",
		"app.kubernetes.io/component":                    "proxy",
		"app.kubernetes.io/managed-by":                   "envoy-gateway",
		"app.kubernetes.io/name":                         "envoy",
		"linkerd.io/control-plane-ns":                    "os-mesh",
	}
	if !selector.Matches(gateway) {
		t.Fatal("app-gateway data plane is excluded")
	}
	for key := range gateway {
		other := maps.Clone(gateway)
		delete(other, key)
		if selector.Matches(other) {
			t.Errorf("allowed a source missing %s", key)
		}
	}
}
