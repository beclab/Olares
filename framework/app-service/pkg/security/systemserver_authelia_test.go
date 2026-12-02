package security

import (
	"reflect"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestSystemServerAutheliaUsesVerifiedMeshedEndpoint(t *testing.T) {
	key := types.NamespacedName{Namespace: "os-framework", Name: "authelia-backend"}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type:      corev1.ServiceTypeClusterIP,
			ClusterIP: "10.96.0.63",
			Selector:  map[string]string{"app": "authelia-backend"},
			Ports:     []corev1.ServicePort{{Protocol: corev1.ProtocolTCP, Port: 9091, TargetPort: intstr.FromInt32(9091)}},
		},
	}
	backend := map[string]string{
		"app": "authelia-backend", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh",
	}
	caller := map[string]string{
		"app": "systemserver", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh",
	}
	if !slices.Contains(PlatformTrafficServices(key.Namespace), key) ||
		!slices.Contains(PlatformTrafficNamespaces(key), key.Namespace) {
		t.Fatal("platform policy writer cannot discover or refresh the Auth Service")
	}
	for _, mode := range []string{"valid", "missing", "retargeted", "different-selector", "external-name", "deleting"} {
		t.Run(mode, func(t *testing.T) {
			service := svc.DeepCopy()
			switch mode {
			case "missing":
				service = nil
			case "retargeted":
				service.Spec.Ports[0].TargetPort = intstr.FromInt32(8080)
			case "different-selector":
				service.Spec.Selector = map[string]string{"app": "other"}
			case "external-name":
				service.Spec.Type = corev1.ServiceTypeExternalName
			case "deleting":
				now := metav1.Now()
				service.DeletionTimestamp = &now
			}
			services := map[types.NamespacedName]*corev1.Service{key: service}
			policies := BuildPlatformTrafficPolicies(key.Namespace, services)
			index := slices.IndexFunc(policies, func(policy netv1.NetworkPolicy) bool {
				return policy.Name == "olares-platform-systemserver-authelia-ingress"
			})
			if index < 0 || !IsTrafficGroupManagedNP(&policies[index]) {
				t.Fatal("Auth ingress must remain owned by the policy controller")
			}
			policy := &policies[index]
			RestrictPlatformHTTPIngress(policy)
			if mode != "valid" {
				if len(policy.Spec.Ingress) != 0 {
					t.Fatalf("invalid Service retained an Auth grant: %+v", policy.Spec.Ingress)
				}
				return
			}
			wantIngress := []netv1.NetworkPolicyIngressRule{{
				From: []netv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels:      map[string]string{"bytetrade.io/ns-type": "user-internal"},
						MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "bytetrade.io/ns-owner", Operator: metav1.LabelSelectorOpExists}},
					},
					PodSelector: &metav1.LabelSelector{MatchLabels: caller},
				}},
				Ports: []netv1.NetworkPolicyPort{tcpPort(4143)},
			}}
			if !reflect.DeepEqual(policy.Spec.Ingress, wantIngress) || !reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, backend) {
				t.Fatalf("ingress includes an unexpected caller, target or port: %+v", policy.Spec)
			}
			selector, err := metav1.LabelSelectorAsSelector(&policy.Spec.PodSelector)
			if err != nil {
				t.Fatal(err)
			}
			strict := labels.Set{
				"app": "authelia-backend", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh",
				"traffic.olares.io/auth-backend-http": "strict",
			}
			if !selector.Matches(labels.Set(backend)) || selector.Matches(strict) {
				t.Fatal("compatibility ingress overlapped the strict Helm-owned profile")
			}
		})
	}
}
