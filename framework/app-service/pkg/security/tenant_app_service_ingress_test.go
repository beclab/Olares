package security

import (
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

func TestTenantSystemServerAppServiceMeshIngress(t *testing.T) {
	owner := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "user-system-alice", UID: "namespace-alice-uid",
		Labels: map[string]string{NamespaceTypeLabel: Internal, NamespaceOwnerLabel: "alice"},
	}}
	policy := TenantSystemServerAppServiceIngress("alice", owner)
	if policy.Name != TenantSystemServerAppServiceIngressName("alice") || policy.Namespace != "os-framework" ||
		!IsSystemServerAppServiceIngress(&policy) || !IsAppServiceManagedExternalNP(&policy) ||
		!HasSystemServerAppServiceIngressForTenant(&policy, "alice", owner.UID) {
		t.Fatalf("expected a controller-owned App Service ingress grant: %+v", policy)
	}
	ref := metav1.GetControllerOf(&policy)
	if ref == nil || ref.Kind != "Namespace" || ref.APIVersion != "v1" || ref.Name != owner.Name || ref.UID != owner.UID || ref.BlockOwnerDeletion != nil {
		t.Fatalf("grant must be owned by this Namespace instance without blocking deletion: %+v", ref)
	}
	if HasSystemServerAppServiceIngressForTenant(&policy, "alice", "recreated-namespace-uid") ||
		HasSystemServerAppServiceIngressForTenant(&policy, "bob", owner.UID) ||
		HasSystemServerAppServiceIngressForTenant(&policy, "alice", "") {
		t.Fatal("stale or different tenant policy satisfied the current source")
	}
	peer := netv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
			"kubernetes.io/metadata.name": "user-system-alice", NamespaceTypeLabel: Internal, NamespaceOwnerLabel: "alice",
		}},
		PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
			"app": "systemserver", "linkerd.io/control-plane-ns": "os-mesh",
		}},
	}
	want := netv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{
			"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required",
		}},
		PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		Ingress:     []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{peer}, Ports: []netv1.NetworkPolicyPort{tcpPort(4143)}}},
	}
	if !reflect.DeepEqual(policy.Spec, want) {
		t.Fatalf("unexpected caller, target or port: %+v", policy.Spec)
	}
	for name, drift := range map[string]func(*netv1.NetworkPolicy){
		"HTTP backend port": func(np *netv1.NetworkPolicy) {
			np.Spec.Ingress[0].Ports = append(np.Spec.Ingress[0].Ports, tcpPort(6755))
		},
		"wrong caller namespace": func(np *netv1.NetworkPolicy) {
			np.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] = "user-system-bob"
		},
		"namespace lacks ownership": func(np *netv1.NetworkPolicy) {
			delete(np.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels, NamespaceOwnerLabel)
		},
		"all callers": func(np *netv1.NetworkPolicy) { np.Spec.Ingress[0].From = nil },
		"plain HTTP caller": func(np *netv1.NetworkPolicy) {
			delete(np.Spec.Ingress[0].From[0].PodSelector.MatchLabels, "linkerd.io/control-plane-ns")
		},
		"all target pods": func(np *netv1.NetworkPolicy) { np.Spec.PodSelector.MatchLabels = nil },
		"unexpected egress isolation": func(np *netv1.NetworkPolicy) {
			np.Spec.PolicyTypes = append(np.Spec.PolicyTypes, netv1.PolicyTypeEgress)
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := policy.DeepCopy()
			drift(changed)
			if !IsTenantSystemServerAppServiceIngressOwned(changed) || IsSystemServerAppServiceIngress(changed) ||
				HasSystemServerAppServiceIngressForTenant(changed, "alice", owner.UID) {
				t.Fatal("controller cannot distinguish policy ownership from valid permissions")
			}
		})
	}
	for name, drift := range map[string]func(*netv1.NetworkPolicy){
		"wrong ownership label": func(np *netv1.NetworkPolicy) { np.Labels[RouteControlManagedByLabel] = "different-controller" },
		"missing owner":         func(np *netv1.NetworkPolicy) { np.OwnerReferences = nil },
		"wrong owner name":      func(np *netv1.NetworkPolicy) { np.OwnerReferences[0].Name = "user-system-bob" },
		"existing Helm owner": func(np *netv1.NetworkPolicy) {
			np.Annotations = map[string]string{"meta.helm.sh/release-name": "os-framework"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := policy.DeepCopy()
			drift(changed)
			if IsTenantSystemServerAppServiceIngressOwned(changed) || IsSystemServerAppServiceIngress(changed) {
				t.Fatal("controller accepted a foreign policy or an unexpected owner reference")
			}
		})
	}
}

func TestTenantSystemServerIngressRequiresRegisteredNamespace(t *testing.T) {
	owner := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "user-system-alice", UID: "namespace-alice-uid",
		Labels: map[string]string{NamespaceTypeLabel: Internal, NamespaceOwnerLabel: "alice"},
	}}
	for _, tenant := range []string{"", "Alice", "alice.example", strings.Repeat("a", 52)} {
		if TenantSystemServerAppServiceIngressName(tenant) != "" || TenantSystemServerAppServiceIngress(tenant, owner).Name != "" {
			t.Fatalf("accepted invalid tenant %q", tenant)
		}
	}
	if name := TenantSystemServerAppServiceIngressName(strings.Repeat("a", 51)); name == "" || len(validation.IsDNS1123Subdomain(name)) != 0 {
		t.Fatalf("largest tenant rejected or rendered an invalid policy name: %q", name)
	}
	if TenantSystemServerAppServiceIngress("alice", nil).Name != "" {
		t.Fatal("created a policy without its source namespace")
	}
	for name, drift := range map[string]func(*corev1.Namespace){
		"missing UID":       func(ns *corev1.Namespace) { ns.UID = "" },
		"wrong type":        func(ns *corev1.Namespace) { ns.Labels[NamespaceTypeLabel] = UserSpace },
		"wrong owner":       func(ns *corev1.Namespace) { ns.Labels[NamespaceOwnerLabel] = "bob" },
		"wrong name":        func(ns *corev1.Namespace) { ns.Name = "user-system-bob" },
		"deleting owner":    func(ns *corev1.Namespace) { now := metav1.Now(); ns.DeletionTimestamp = &now },
		"terminating owner": func(ns *corev1.Namespace) { ns.Status.Phase = corev1.NamespaceTerminating },
	} {
		t.Run(name, func(t *testing.T) {
			changed := owner.DeepCopy()
			drift(changed)
			if TenantSystemServerAppServiceIngress("alice", changed).Name != "" {
				t.Fatal("created a grant for an unverified namespace")
			}
		})
	}
}
