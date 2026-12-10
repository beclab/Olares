package networkpolicy

import (
	"fmt"
	"maps"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const ReceiverComponent = "mesh-receiver"
const ComponentLabel = "app.kubernetes.io/component"

// GatewayReceiver binds the Entry data plane to a single declared Service port.
// The Service target port covers CNIs enforcing before Linkerd's inbound redirect.
func GatewayReceiver(svc *core.Service, port int32, pods ...core.Pod) *netv1.NetworkPolicy {
	source := namespacedPeer("os-gateway", meshedSelector(rules.WorkloadSelector("os-gateway.app-gateway")))
	return receiver(svc, port, fmt.Sprintf("mesh-entry-%s-%d", svc.Name, port), source, pods)
}

// EntryVerifyReceiver is bound to the gateway-only verification listener.
func EntryVerifyReceiver(svc *core.Service) *netv1.NetworkPolicy {
	if svc == nil || svc.Namespace != frameworkmesh.Namespace || svc.Name != frameworkmesh.EntryVerify ||
		svc.Spec.Type != core.ServiceTypeClusterIP || !maps.Equal(svc.Spec.Selector, map[string]string{"app": "authelia-backend"}) ||
		len(svc.Spec.Ports) != 1 {
		return nil
	}
	port := svc.Spec.Ports[0]
	if port.Port != frameworkmesh.EntryVerifyPort || port.TargetPort != intstr.FromInt32(frameworkmesh.EntryVerifyPort) || port.Protocol != core.ProtocolTCP {
		return nil
	}
	return GatewayReceiver(svc, frameworkmesh.EntryVerifyPort)
}

// AuthReceiver admits the tenant proxy on the shared Authelia login listener.
// The caller namespace is an immutable Kubernetes name. A tenant's other Pods
// and the API's native nonce port are outside this contract.
func AuthReceiver(svc *core.Service, proxyNamespace string) *netv1.NetworkPolicy {
	if tenantName(proxyNamespace) == "" || svc.Namespace != "os-framework" || !authService(svc, "authelia-backend") {
		return nil
	}
	return receiver(svc, rules.Receiver(frameworkmesh.AuthServer).Port, "mesh-auth-from-"+proxyNamespace, namespacedPeer(proxyNamespace, meshedSelector(rules.WorkloadSelector("tenant-system.systemserver"))), nil)
}

// DirectTenantAuthAlias distinguishes the two supported tenant login contracts.
func DirectTenantAuthAlias(alias *core.Service) (bool, error) {
	tenant, ok := strings.CutPrefix(alias.Namespace, "user-space-")
	if !ok || tenantName("user-system-"+tenant) == "" || alias.Name != "authelia-backend-svc" ||
		alias.DeletionTimestamp != nil || alias.Spec.Type != core.ServiceTypeExternalName {
		return false, fmt.Errorf("invalid tenant Auth Service alias")
	}
	switch alias.Spec.ExternalName {
	case "authelia-backend.os-framework.svc.cluster.local":
		return true, nil
	case "authelia-backend.user-system-" + tenant + ".svc.cluster.local":
		return false, nil
	default:
		return false, fmt.Errorf("unexpected tenant Auth Service target")
	}
}

// LiveTenantSpace verifies the platform's namespace ownership before deriving a tenant grant.
func LiveTenantSpace(space *core.Namespace, tenant string) bool {
	return space != nil && tenantName("user-system-"+tenant) != "" && space.Name == "user-space-"+tenant && space.UID != "" && space.DeletionTimestamp == nil &&
		space.Labels["bytetrade.io/ns-owner"] == tenant && space.Labels["bytetrade.io/ns-type"] == "user-space"
}

// DirectLoginReceiver admits the two meshed login frontends before they become ready.
func DirectLoginReceiver(svc *core.Service, space *core.Namespace) *netv1.NetworkPolicy {
	tenant, ok := strings.CutPrefix(space.Name, "user-space-")
	if !ok || !LiveTenantSpace(space, tenant) ||
		svc == nil || svc.Namespace != frameworkmesh.Namespace || !authService(svc, "authelia-backend") {
		return nil
	}
	source := namespacedPeer(space.Name, map[string]string{"linkerd.io/control-plane-ns": "os-mesh"})
	source.PodSelector.MatchExpressions = []meta.LabelSelectorRequirement{{Key: "app", Operator: meta.LabelSelectorOpIn, Values: []string{"authelia", "wizard"}}}
	p := receiver(svc, 9091, "mesh-auth-from-"+space.Name, source, nil)
	if p != nil {
		p.Spec.PodSelector.MatchLabels["traffic.olares.io/auth-backend-http"] = "strict"
		p.Labels[BFLNamespaceUIDLabel] = string(space.UID)
	}
	return p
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

func receiver(svc *core.Service, port int32, name string, source netv1.NetworkPolicyPeer, pods []core.Pod) *netv1.NetworkPolicy {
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
			if len(validation.IsValidPortName(dst.StrVal)) != 0 || strings.HasPrefix(dst.StrVal, "linkerd-") {
				return nil
			}
			dst = intstr.FromInt32(namedWorkloadPort(svc.Namespace, target, dst.StrVal, pods))
		}
		if dst.Type != intstr.Int || !IsWorkloadTCPPort(dst.IntVal) {
			return nil
		}
		tcp := core.ProtocolTCP
		p := tenantIngress(name, svc.Namespace, target, netv1.NetworkPolicyIngressRule{
			From: []netv1.NetworkPolicyPeer{source}, Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort()), {Protocol: &tcp, Port: &dst}},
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

// IsWorkloadTCPPort excludes listeners reserved by the platform and sidecar.
func IsWorkloadTCPPort(port int32) bool {
	switch port {
	case 3389, 4140, 4143, 4190, 4191:
		return false
	}
	return port > 0 && port <= 65535
}

// Compile a number into the NP. A later Pod cannot rebind a published port
// name to a sidecar listener in the interval before the next reconciliation.
func namedWorkloadPort(namespace string, target map[string]string, name string, pods []core.Pod) int32 {
	selector := labels.SelectorFromSet(target)
	var common int32
	for i := range pods {
		pod := &pods[i]
		if pod.Namespace != namespace || !selector.Matches(labels.Set(pod.Labels)) {
			continue
		}
		if pod.Status.Phase == core.PodSucceeded || pod.Status.Phase == core.PodFailed {
			continue
		}
		if pod.UID == "" || pod.Spec.HostNetwork {
			return 0
		}
		number := PodWorkloadTCPPort(pod, name)
		if number == 0 || (common != 0 && number != common) {
			return 0
		}
		common = number
	}
	return common
}

// PodWorkloadTCPPort resolves a name on application containers and native
// sidecars. One-shot init containers cannot serve ongoing application traffic.
func PodWorkloadTCPPort(pod *core.Pod, name string) int32 {
	var number int32
	read := func(c *core.Container) bool {
		for _, p := range c.Ports {
			if p.Name != name || (p.Protocol != "" && p.Protocol != core.ProtocolTCP) {
				continue
			}
			if c.Name == "linkerd-proxy" || !IsWorkloadTCPPort(p.ContainerPort) || number != 0 {
				return false
			}
			number = p.ContainerPort
		}
		return true
	}
	for i := range pod.Spec.Containers {
		if !read(&pod.Spec.Containers[i]) {
			return 0
		}
	}
	for i := range pod.Spec.InitContainers {
		c := &pod.Spec.InitContainers[i]
		if c.RestartPolicy != nil && *c.RestartPolicy == core.ContainerRestartPolicyAlways && !read(c) {
			return 0
		}
	}
	return number
}
