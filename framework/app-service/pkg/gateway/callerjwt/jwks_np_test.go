package callerjwt

import (
	"context"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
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
	r := &IssuerReconciler{Client: c, Scheme: scheme}
	r.issuer.Store(issuer)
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

	var writes networkingv1.NetworkPolicyList
	require.NoError(t, c.List(context.Background(), &writes))
	require.Empty(t, writes.Items, "issuer must not write policies")
	require.Equal(t, "8444", svc.Annotations[jwksPortAnnotation])
	np := compiledJWKS(t, 8444)
	require.Equal(t, network.Executor, np.Labels[network.ManagedBy])
	require.Equal(t, "app-service", np.Spec.PodSelector.MatchLabels["tier"])
	if len(np.Spec.Ingress) != 1 {
		t.Fatalf("ingress rules = %d, want 1", len(np.Spec.Ingress))
	}
	rule := np.Spec.Ingress[0]
	if len(rule.From) != 1 || rule.From[0].NamespaceSelector == nil {
		t.Fatalf("from = %#v", rule.From)
	}
	if got := rule.From[0].NamespaceSelector.MatchLabels[corev1.LabelMetadataName]; got != "os-gateway" {
		t.Fatalf("from ns = %q, want %q", got, "os-gateway")
	}
	if len(rule.Ports) != 1 || rule.Ports[0].Port == nil {
		t.Fatalf("ports = %#v", rule.Ports)
	}
	wantPort := intstr.FromInt(8444)
	if *rule.Ports[0].Port != wantPort {
		t.Fatalf("port = %v, want %v", *rule.Ports[0].Port, wantPort)
	}

	require.Equal(t, np, compiledJWKS(t, 8444))
}
func compiledJWKS(t *testing.T, port int32) networkingv1.NetworkPolicy {
	t.Helper()
	catalog, err := network.Load()
	require.NoError(t, err)
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: JWKSServiceNamespace, UID: "framework"}, Status: corev1.NamespaceStatus{Phase: corev1.NamespaceActive}}
	list, err := catalog.Compile(network.Inputs{Namespace: ns, JWKS: port})
	require.NoError(t, err)
	for _, p := range list {
		if p.Name == network.KeysIngress {
			return p
		}
	}
	t.Fatal("missing JWKS policy")
	return networkingv1.NetworkPolicy{}
}
func TestDesiredJWKSIngressNPShape(t *testing.T) {
	np := compiledJWKS(t, 9445)
	require.Equal(t, JWKSServiceNamespace, np.Namespace)
	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, np.Spec.PolicyTypes)
	require.Equal(t, intstr.FromInt(9445), *np.Spec.Ingress[0].Ports[0].Port)
}
