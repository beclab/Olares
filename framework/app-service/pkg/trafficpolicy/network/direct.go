package network

import (
	"encoding/json"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

const directPrefix = "app-direct-"

type directTarget struct {
	name, binding string
	selector      map[string]string
	protocol      core.Protocol
	port          int32
}

type listener struct {
	host         string
	port, expose int32
	protocol     core.Protocol
}

func releaseService(svc *core.Service, release, ns string) bool {
	return svc != nil && svc.UID != "" && svc.DeletionTimestamp == nil &&
		svc.Spec.Type == core.ServiceTypeClusterIP && len(svc.Spec.Selector) > 0 &&
		svc.Labels[ManagedBy] == "Helm" && svc.Annotations["meta.helm.sh/release-name"] == release &&
		svc.Annotations["meta.helm.sh/release-namespace"] == ns
}

func hasDirectPorts(a *app.Application) bool {
	return !a.Spec.IsSysApp && a.Annotations[access.DirectKey] != "" && len(a.Spec.Ports) > 0
}

// The installed manager and Application must independently agree on the
// listener. Only the latter contains the expanded TCP/UDP pairs used by L4.
func (x Index) directTargets(ns *core.Namespace) []directTarget {
	name, owner := ns.Labels[constants.ApplicationNameLabel], ns.Labels[constants.ApplicationInstallUserLabel]
	if _, middleware := ns.Labels[security.NamespaceMiddlewareLabel]; middleware || ns.Labels[security.NamespaceTypeLabel] != "" ||
		!x.verified(ns) || !apputils.MatchesAppNamespace(ns, name, owner, false) ||
		ns.Labels[security.NamespaceOwnerLabel] != owner || !directNamespace(ns.Name, name, owner) {
		return nil
	}
	key := app.AppResourceName(name, ns.Name)
	var a *app.Application
	for _, item := range x.apps[ns.Name] {
		if item.Name == key {
			a = item
		}
	}
	if a == nil || !hasDirectPorts(a) || a.Spec.Name != name || a.Spec.Owner != owner || a.Spec.Appid == "" || a.Spec.DeploymentName == "" ||
		a.Annotations[access.WorkloadKey] == "" {
		return nil
	}
	var cfg struct {
		Ports     []app.ServicePort
		Entrances []app.Entrance
	}
	var mgr *app.ApplicationManager
	for _, m := range x.managers[name] {
		if m.Name == key && m.Spec.Type == app.App && m.Spec.AppOwner == owner && m.Spec.AppNamespace == ns.Name {
			mgr = m
		}
	}
	var pod access.DirectPorts
	if mgr == nil || json.Unmarshal([]byte(mgr.Spec.Config), &cfg) != nil ||
		json.Unmarshal([]byte(a.Annotations[access.DirectKey]), &pod) != nil || len(pod.Skip) > 384 {
		return nil
	}

	services := x.services[ns.Name]
	// An alias to a web backend must not turn an HTTP entrance into a
	// raw stream. Compare resolved target ports, including named ports.
	web := map[int32]bool{}
	for _, e := range slices.Concat(a.Spec.Entrances, a.Spec.SharedEntrances, cfg.Entrances) {
		if e.Host == "" || e.Port <= 0 {
			continue
		}
		web[serviceTarget(services[e.Host], e.Port, core.ProtocolTCP, pod)] = true
	}
	approved := make(map[listener]bool, len(cfg.Ports))
	for _, p := range cfg.Ports {
		approved[listener{p.Host, p.Port, p.ExposePort, core.Protocol(strings.ToUpper(p.Protocol))}] = true
	}
	var out []directTarget
	seen := map[string]bool{}
	for _, p := range a.Spec.Ports {
		protocol := core.Protocol(strings.ToUpper(p.Protocol))
		if protocol == "" {
			protocol = core.ProtocolTCP
		}
		svc := services[p.Host]
		if !approved[listener{p.Host, p.Port, p.ExposePort, protocol}] && !approved[listener{p.Host, p.Port, p.ExposePort, ""}] {
			continue
		}
		if !releaseService(svc, name, ns.Name) || p.ExposePort < 1 || p.ExposePort > 65535 ||
			(protocol != core.ProtocolTCP && protocol != core.ProtocolUDP) {
			continue
		}
		port := serviceTarget(svc, p.Port, protocol, pod)
		if !pod.Includes(port) || protocol == core.ProtocolTCP && (web[0] || web[port]) {
			continue
		}
		selector := maps.Clone(svc.Spec.Selector)
		required := map[string]string{
			constants.ApplicationNameLabel: name, constants.ApplicationOwnerLabel: owner,
			"linkerd.io/control-plane-ns":                security.MeshControlPlaneNamespace,
			access.DirectLabel + strconv.Itoa(int(port)): "true",
		}
		maps.Copy(selector, required)
		if !metadataMatches(selector, svc.Spec.Selector) {
			continue
		}
		key := directPrefix + digest([]any{svc.Name, p.Port, protocol})[:24]
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, directTarget{
			name:     key,
			binding:  digest([]any{mgr.UID, a.UID, a.Annotations[access.WorkloadKey], svc.UID, p}),
			selector: selector, protocol: protocol, port: port,
		})
	}
	return out
}

func directNamespace(ns, name, owner string) bool {
	user, _ := security.IsUserInternalNamespaces(ns)
	return name != "" && owner != "" && !user && !isInfrastructure(ns) && !strings.HasPrefix(ns, "os-") &&
		(ns == name+"-"+owner || ns == apputils.SharedAppNamespace(name))
}

func serviceTarget(svc *core.Service, port int32, protocol core.Protocol, pod access.DirectPorts) int32 {
	if svc == nil || port <= 0 || port > 65535 {
		return 0
	}
	for _, p := range svc.Spec.Ports {
		if p.Port == port && p.Protocol == protocol {
			if p.TargetPort.Type == intstr.String {
				return pod.Named(p.TargetPort.StrVal, protocol)
			}
			return p.TargetPort.IntVal
		}
	}
	return 0
}

func (t directTarget) policy(ns string, peers []net.NetworkPolicyPeer) net.NetworkPolicy {
	p := net.NetworkPolicy{
		ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: t.name, Annotations: map[string]string{access.DirectKey: t.binding}},
		Spec: net.NetworkPolicySpec{
			PodSelector: meta.LabelSelector{MatchLabels: maps.Clone(t.selector)},
			PolicyTypes: []net.PolicyType{net.PolicyTypeIngress},
			Ingress: []net.NetworkPolicyIngressRule{{
				From:  peers,
				Ports: []net.NetworkPolicyPort{{Protocol: ptr.To(t.protocol), Port: ptr.To(intstr.FromInt32(t.port))}},
			}},
		},
	}
	p.Annotations[RouteKey] = digest([]any{p.Name, ns, t.binding, p.Spec})
	return p
}

func isDirect(p *net.NetworkPolicy) bool {
	return strings.HasPrefix(p.Name, directPrefix) && p.Annotations[access.DirectKey] != ""
}

// The caller verifies the controller, namespace and installation UIDs.
// A direct exception must also preserve the exact bound spec and host peers.
func validDirectPolicy(p *net.NetworkPolicy) bool {
	s := p.Spec
	l := s.PodSelector.MatchLabels
	if !ingressOnly(s) || len(s.Ingress) != 1 || len(s.Ingress[0].Ports) != 1 || len(s.Ingress[0].From) == 0 ||
		len(s.PodSelector.MatchExpressions) != 0 || l["linkerd.io/control-plane-ns"] != security.MeshControlPlaneNamespace ||
		!directNamespace(p.Namespace, l[constants.ApplicationNameLabel], l[constants.ApplicationOwnerLabel]) ||
		p.Annotations[RouteKey] != digest([]any{p.Name, p.Namespace, p.Annotations[access.DirectKey], s}) {
		return false
	}
	port := s.Ingress[0].Ports[0]
	if port.Port == nil || port.Protocol == nil || (*port.Protocol != core.ProtocolTCP && *port.Protocol != core.ProtocolUDP) ||
		port.Port.Type != intstr.Int || port.EndPort != nil || l[access.DirectLabel+port.Port.String()] != "true" {
		return false
	}
	for _, peer := range s.Ingress[0].From {
		if peer.IPBlock == nil || len(peer.IPBlock.Except) != 0 || peer.NamespaceSelector != nil || peer.PodSelector != nil {
			return false
		}
		cidr, err := netip.ParsePrefix(peer.IPBlock.CIDR)
		if err != nil || !cidr.IsSingleIP() || !cidr.Addr().IsGlobalUnicast() || cidr.Addr().Is4In6() {
			return false
		}
	}
	return true
}
