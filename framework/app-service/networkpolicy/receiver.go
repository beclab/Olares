package networkpolicy

import (
	"fmt"
	"maps"
	"strings"

	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const ReceiverComponent = "mesh-receiver"
const ComponentLabel = "app.kubernetes.io/component"

// GatewayReceiver binds the Entry data plane to a single declared Service port.
// The Service target port covers CNIs enforcing before Linkerd's inbound redirect.
func GatewayReceiver(svc *core.Service, port int32) *netv1.NetworkPolicy {
	source := namespacedPeer("os-gateway", map[string]string{
		"gateway.envoyproxy.io/owning-gateway-name":      "app-gateway",
		"gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway",
		"app.kubernetes.io/component":                    "proxy", "app.kubernetes.io/managed-by": "envoy-gateway",
		"app.kubernetes.io/name": "envoy", "linkerd.io/control-plane-ns": "os-mesh",
	})
	return receiver(svc, port, fmt.Sprintf("mesh-entry-%s-%d", svc.Name, port), source)
}

// AuthReceiver admits the tenant proxy on the shared Authelia login listener.
// The caller namespace is an immutable Kubernetes name. A tenant's other Pods
// and the API's native nonce port are outside this contract.
func AuthReceiver(svc *core.Service, proxyNamespace string) *netv1.NetworkPolicy {
	if tenantName(proxyNamespace) == "" || svc.Namespace != "os-framework" || !authService(svc, "authelia-backend") {
		return nil
	}
	return receiver(svc, 9091, "mesh-auth-from-"+proxyNamespace, namespacedPeer(proxyNamespace, meshedApp("systemserver")))
}

func IsTenantAuthProxy(svc *core.Service) bool {
	return tenantName(svc.Namespace) != "" && authService(svc, "systemserver")
}

func authService(svc *core.Service, app string) bool {
	if svc.Name != "authelia-backend" || svc.Spec.Type != core.ServiceTypeClusterIP ||
		!maps.Equal(svc.Spec.Selector, map[string]string{"app": app}) {
		return false
	}
	for _, p := range svc.Spec.Ports {
		if p.Port == 9091 && p.Protocol == core.ProtocolTCP && p.TargetPort == intstr.FromInt32(9091) {
			return true
		}
	}
	return false
}

func receiver(svc *core.Service, port int32, name string, source netv1.NetworkPolicyPeer) *netv1.NetworkPolicy {
	if svc.UID == "" || svc.DeletionTimestamp != nil || len(svc.Spec.Selector) == 0 || svc.Spec.Type == core.ServiceTypeExternalName {
		return nil
	}
	target := maps.Clone(svc.Spec.Selector)
	const label = "linkerd.io/control-plane-ns"
	if ns, exists := target[label]; exists && ns != "os-mesh" {
		return nil
	}
	target[label] = "os-mesh"
	for _, sp := range svc.Spec.Ports {
		if sp.Port != port || port <= 0 || port > 65535 || (sp.Protocol != "" && sp.Protocol != core.ProtocolTCP) {
			continue
		}
		dst := sp.TargetPort
		if dst == (intstr.IntOrString{}) {
			dst = intstr.FromInt32(port)
		}
		if dst.Type == intstr.String {
			// A Pod port name selects the actual container port on each replica.
			if len(validation.IsValidPortName(dst.StrVal)) != 0 || strings.HasPrefix(dst.StrVal, "linkerd-") {
				return nil
			}
		} else {
			switch dst.IntVal {
			case 3389, 4140, 4143, 4190, 4191:
				return nil
			}
			if dst.Type != intstr.Int || dst.IntVal <= 0 || dst.IntVal > 65535 {
				return nil
			}
		}
		tcp := core.ProtocolTCP
		p := tenantIngress(name, svc.Namespace, target, netv1.NetworkPolicyIngressRule{
			From: []netv1.NetworkPolicyPeer{source}, Ports: []netv1.NetworkPolicyPort{TCP(4143), {Protocol: &tcp, Port: &dst}},
		})
		p.Labels[ComponentLabel] = ReceiverComponent
		owner := meta.NewControllerRef(svc, core.SchemeGroupVersion.WithKind("Service"))
		// The controller can read Services but must not block their deletion.
		owner.BlockOwnerDeletion = nil
		p.OwnerReferences = []meta.OwnerReference{*owner}
		return &p
	}
	return nil
}
