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

func TestSystemServerUsesVerifiedMeshedEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name, service, app string
		port, targetPort   int32
	}{
		{name: "authelia", service: "authelia-backend", app: "authelia-backend", port: 9091, targetPort: 9091},
		{name: "vault", service: "vault-server", app: "vault-server", port: 3000, targetPort: 3000},
		{name: "files", service: "files-service", app: "files", port: 80, targetPort: 80},
		{name: "market", service: "appstore-svc", app: "appstore", port: 81, targetPort: 8080},
		{name: "monitoring", service: "monitoring-server", app: "monitoring-server", port: 80, targetPort: 8000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkSystemServerMeshIngress(t, tc.name, tc.service, tc.app, tc.port, tc.targetPort)
		})
	}
}

func checkSystemServerMeshIngress(t *testing.T, name, serviceName, app string, port, targetPort int32) {
	t.Helper()
	key := types.NamespacedName{Namespace: "os-framework", Name: serviceName}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: corev1.ServiceSpec{
			Type:      corev1.ServiceTypeClusterIP,
			ClusterIP: "10.96.0.63",
			Selector:  map[string]string{"app": app},
			Ports:     []corev1.ServicePort{{Protocol: corev1.ProtocolTCP, Port: port, TargetPort: intstr.FromInt32(targetPort)}},
		},
	}
	backend := map[string]string{
		"app": app, "linkerd.io/control-plane-ns": "os-mesh",
	}
	if name == "vault" {
		svc.Spec.Ports = append(svc.Spec.Ports, corev1.ServicePort{
			Name: "admin", Protocol: corev1.ProtocolTCP, Port: 3010, TargetPort: intstr.FromInt32(3010),
		})
	} else {
		backend["traffic.olares.io/platform-mesh"] = "true"
	}
	caller := map[string]string{
		"app": "systemserver", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh",
	}
	if !slices.Contains(PlatformTrafficServices(key.Namespace), key) ||
		!slices.Contains(PlatformTrafficNamespaces(key), key.Namespace) {
		t.Fatal("platform policy writer cannot discover or refresh the Service")
	}
	for _, mode := range []string{"valid", "missing", "retargeted", "different-selector", "external-name", "deleting"} {
		t.Run(mode, func(t *testing.T) {
			service := svc.DeepCopy()
			switch mode {
			case "missing":
				service = nil
			case "retargeted":
				service.Spec.Ports[0].TargetPort = intstr.FromInt32(targetPort + 1)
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
				return policy.Name == "olares-platform-systemserver-"+name+"-ingress"
			})
			if index < 0 || !IsTrafficGroupManagedNP(&policies[index]) {
				t.Fatal("ingress must remain owned by the policy controller")
			}
			policy := &policies[index]
			RestrictPlatformHTTPIngress(policy)
			if mode != "valid" {
				if len(policy.Spec.Ingress) != 0 {
					t.Fatalf("invalid Service retained a grant: %+v", policy.Spec.Ingress)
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
				"app": app, "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh",
				"traffic.olares.io/auth-backend-http": "strict", "traffic.olares.io/market-backend-mtls": "required",
			}
			if !selector.Matches(labels.Set(backend)) || (name == "authelia" || name == "market") && selector.Matches(strict) {
				t.Fatal("compatibility ingress overlapped the strict Helm-owned profile")
			}
			if selector.Matches(labels.Set{"app": app, "traffic.olares.io/platform-mesh": "true"}) {
				t.Fatal("ingress selected an unenrolled backend")
			}
		})
	}
}
