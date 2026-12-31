package access

import (
	"fmt"
	"maps"
	"slices"

	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const GatewayEntry = Group + "/gateway-entry"

// GuardedReceiver requires the existing proxy to refuse every undeclared port.
// The alias exposes no additional socket and must never resolve to a backend.
func GuardedReceiver(m *metav1.ObjectMeta, spec *core.PodSpec) bool {
	if spec.HostNetwork || m.Annotations["config.linkerd.io/default-inbound-policy"] != "deny" ||
		m.Annotations["config.linkerd.io/skip-inbound-ports"] != "" || m.Annotations["config.linkerd.io/skip-subnets"] != "" {
		return false
	}
	found := false
	for _, containers := range [][]core.Container{spec.Containers, spec.InitContainers} {
		for _, c := range containers {
			for _, port := range c.Ports {
				if port.Name != "mesh-api-in" {
					continue
				}
				if found || port.ContainerPort != 4143 || port.Protocol != core.ProtocolTCP {
					return false
				}
				found = true
			}
		}
	}
	return found
}

// Receiver pins the release-approved listener, including the selector used
// by the network policy. A Service alone cannot attest pod identity.
type Receiver struct {
	Instance
	Service, PortName string
	ServiceUID        types.UID
	Port, TargetPort  int32
	Selector          map[string]string
}

// Endpoints must contain all selected Pods and all slices for the Service.
// MeshPods comes from independent proxy and port coverage verification.
type Endpoints struct {
	Namespace core.Namespace
	Account   core.ServiceAccount
	Service   core.Service
	Pods      []core.Pod
	Slices    []discovery.EndpointSlice
	MeshPods  map[types.UID]bool
	parents   map[types.UID]types.UID
}

func (r Receiver) marketUser() bool {
	return r.Namespace == "os-framework" && r.Service == "market-user" && r.Account == "market-sa"
}

// The user Service selects only injected Pods. Keep the workload selector
// unchanged for Linkerd so its deny policy covers the whole Deployment.
func (r Receiver) serviceSelector() map[string]string {
	if !r.marketUser() {
		return r.Selector
	}
	selector := maps.Clone(r.Selector)
	selector["linkerd.io/control-plane-ns"] = "os-mesh"
	return selector
}

// Check the same port ownership in the workload template and in each live Pod.
// Neither an application container nor a one-shot init may host the JWT listener.
func (r Receiver) listenerPort(spec *core.PodSpec, target intstr.IntOrString) (int32, error) {
	if !r.marketUser() {
		return ContainerPort(spec.Containers, target)
	}
	if target != intstr.FromInt32(8191) {
		return 0, fmt.Errorf("unexpected Market user port")
	}
	ownsPort := func(c core.Container) bool {
		return slices.ContainsFunc(c.Ports, func(p core.ContainerPort) bool {
			return p.Protocol == core.ProtocolTCP && p.ContainerPort == target.IntVal
		})
	}
	if slices.ContainsFunc(spec.Containers, ownsPort) {
		return 0, fmt.Errorf("Market user port conflicts with application")
	}
	i := slices.IndexFunc(spec.InitContainers, ownsPort)
	if i < 0 {
		return 0, fmt.Errorf("missing Market user listener")
	}
	c := &spec.InitContainers[i]
	if c.Name != "olares-mesh-receiver" || c.RestartPolicy == nil || *c.RestartPolicy != core.ContainerRestartPolicyAlways {
		return 0, fmt.Errorf("expected native Market user receiver")
	}
	return ContainerPort(spec.InitContainers, target)
}

func (r Receiver) registration(set *unstructured.Unstructured) error {
	if !Current(set, "AppCapabilitySet") || !r.complete() || r.ServiceUID == "" || len(r.Selector) == 0 || r.TargetPort < 1 || r.TargetPort > 65535 {
		return fmt.Errorf("incomplete receiver registration")
	}
	target, err := Target(set)
	if err != nil || target.Namespace != r.Namespace || target.Service != r.Service || target.PortName != r.PortName || target.Account != r.Account ||
		target.Workload != nil && (target.Port != r.Port || target.TargetPort.Type == intstr.Int && target.TargetPort.IntVal != r.TargetPort) {
		return fmt.Errorf("capability target differs from registration")
	}
	return nil
}

func (r Receiver) Validate(set *unstructured.Unstructured, live Endpoints) error {
	if err := r.registration(set); err != nil {
		return err
	}
	ns, sa, svc := live.Namespace, live.Account, live.Service
	if ns.Name != r.Namespace || ns.UID != r.NamespaceUID || ns.DeletionTimestamp != nil || sa.Namespace != ns.Name || sa.Name != r.Account || sa.UID != r.AccountUID || sa.DeletionTimestamp != nil {
		return fmt.Errorf("receiver namespace or account changed")
	}
	if svc.Namespace != ns.Name || svc.Name != r.Service || svc.UID != r.ServiceUID || svc.DeletionTimestamp != nil || svc.Spec.Type != core.ServiceTypeClusterIP || !maps.Equal(svc.Spec.Selector, r.serviceSelector()) || svc.Spec.PublishNotReadyAddresses {
		return fmt.Errorf("unrecognized receiver service")
	}
	target, err := Target(set)
	if err != nil {
		return err
	}
	found := false
	for _, p := range svc.Spec.Ports {
		if p.Name != r.PortName {
			continue
		}
		if (target.Workload != nil && p.TargetPort != target.TargetPort) || found || p.Protocol != core.ProtocolTCP || p.Port != r.Port || p.Port < 1 || p.Port > 65535 {
			return fmt.Errorf("invalid service listener")
		}
		found = true
		for _, pod := range live.Pods {
			if !r.accepts(pod, p.TargetPort, live) || Standalone(set) && !GuardedReceiver(&pod.ObjectMeta, &pod.Spec) {
				return fmt.Errorf("unverified service pod")
			}
		}
	}
	if !found || len(live.Pods) == 0 {
		return fmt.Errorf("no verified listener")
	}
	return r.checkSlices(live)
}

func podReady(p *core.Pod) bool {
	return slices.ContainsFunc(p.Status.Conditions, func(c core.PodCondition) bool {
		return c.Type == core.PodReady && c.Status == core.ConditionTrue
	})
}

func (r Receiver) accepts(p core.Pod, target intstr.IntOrString, live Endpoints) bool {
	owner := metav1.GetControllerOf(&p)
	if !live.MeshPods[p.UID] || p.UID == "" || p.Namespace != r.Namespace || p.DeletionTimestamp != nil || p.Spec.HostNetwork || p.Spec.ServiceAccountName != r.Account || owner == nil || (owner.UID != r.WorkloadUID && live.parents[owner.UID] != r.WorkloadUID) || p.Labels["linkerd.io/control-plane-ns"] != "os-mesh" || p.Annotations["config.linkerd.io/skip-inbound-ports"] != "" {
		return false
	}
	for k, v := range r.Selector {
		if actual, ok := p.Labels[k]; !ok || actual != v {
			return false
		}
	}
	if !podReady(&p) {
		return false
	}
	port, err := r.listenerPort(&p.Spec, target)
	return err == nil && port == r.TargetPort && !opaquePort(p.Annotations["config.linkerd.io/opaque-ports"], port)
}

// WizardReady validates the sole local activation endpoint. This does not
// relax the ClusterIP-only validation for ordinary capability receivers.
func (r Receiver) WizardReady(live Endpoints) bool {
	if r.Service != "wizard" || r.Account != "bfl-wizard" || r.TargetPort != 80 || len(live.Pods) != 1 || len(live.Slices) != 1 || len(live.Slices[0].Endpoints) != 1 || len(live.Slices[0].Ports) != 1 {
		return false
	}
	return r.accepts(live.Pods[0], intstr.FromInt32(80), live) && r.checkSlices(live) == nil
}

func (r Receiver) checkSlices(live Endpoints) error {
	pods := map[types.UID]*core.Pod{}
	for i := range live.Pods {
		p := &live.Pods[i]
		pods[p.UID] = p
	}
	seen := map[types.UID]bool{}
	for _, s := range live.Slices {
		owner := metav1.GetControllerOf(&s)
		if s.Namespace != r.Namespace || s.DeletionTimestamp != nil || owner == nil || owner.UID != r.ServiceUID || s.Labels[discovery.LabelServiceName] != r.Service {
			return fmt.Errorf("unowned endpoint slice")
		}
		found := false
		for _, port := range s.Ports {
			if port.Name == nil || *port.Name != r.PortName {
				continue
			}
			if found || port.Protocol == nil || *port.Protocol != core.ProtocolTCP || port.Port == nil || *port.Port != r.TargetPort {
				return fmt.Errorf("unexpected endpoint port")
			}
			found = true
		}
		if !found {
			return fmt.Errorf("missing endpoint port")
		}
		for _, ep := range s.Endpoints {
			ref := ep.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.Namespace != r.Namespace || ep.Conditions.Ready == nil || !*ep.Conditions.Ready || (ep.Conditions.Terminating != nil && *ep.Conditions.Terminating) {
				return fmt.Errorf("endpoint not ready")
			}
			p := pods[ref.UID]
			if p == nil || p.Name != ref.Name || len(ep.Addresses) == 0 {
				return fmt.Errorf("unexpected endpoint target")
			}
			for _, addr := range ep.Addresses {
				if !slices.Contains(p.Status.PodIPs, core.PodIP{IP: addr}) {
					return fmt.Errorf("unverified endpoint address")
				}
			}
			seen[p.UID] = true
		}
	}
	if len(seen) != len(pods) {
		return fmt.Errorf("incomplete endpoint coverage")
	}
	return nil
}
