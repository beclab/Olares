package rules

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

type Workload struct {
	Namespace string
	Selector  map[string]string
}

type Service struct {
	Namespace, Service, PortName string
	Selector                     map[string]string
	Port, TargetPort             int32
}

type ForwardingOptions struct {
	Forwarding                       string
	NativeIngress, Unmeshed, PodOnly bool
	TargetLabels                     map[string]string
}

type flow struct {
	ForwardingOptions
	Name, Caller, Target, DirectTarget string
	LegacyOnly                         bool
}

type controlPeer struct {
	Name, Caller string
	Port         int32
}

type MiddlewareCaller struct{ Flow, Namespace, Label, Value string }

type MiddlewareService struct {
	Policy, Service, NamedTarget string
	Port, TargetPort             int32
	Callers                      []MiddlewareCaller
}

type TransportFlow struct {
	Name   string
	Caller Workload
	Target Service
}

// Individual tenant names are runtime identities. The shipped catalog may
// refer only to a platform namespace or the tenant currently being reconciled.
func platformScope(s string) bool {
	return len(validation.IsDNS1123Label(s)) == 0 && (strings.HasPrefix(s, "os-") || strings.HasPrefix(s, "kubesphere-") || s == "kube-system")
}

func transportScope(s string) bool {
	return s == "tenant-space" || s == "tenant-system" || platformScope(s)
}

func (c catalog) validateTransport() error {
	dns := func(s string) bool { return len(validation.IsDNS1123Label(s)) == 0 }
	port := func(n int32) bool { return n > 0 && n <= 65535 }
	for key, w := range c.TransportWorkloads {
		if !transportScope(w.Namespace) || !validSelector(w.Selector) {
			return fmt.Errorf("invalid transport workload %s", key)
		}
	}
	for key, s := range c.TransportServices {
		if !transportScope(s.Namespace) || !dns(s.Service) || !validSelector(s.Selector) || !port(s.Port) || !port(s.TargetPort) || (s.PortName != "" && len(validation.IsValidPortName(s.PortName)) != 0) {
			return fmt.Errorf("invalid transport Service %s", key)
		}
	}
	for _, g := range []string{"native", "vault", "auth", "files", "market", "monitoring"} {
		services := c.LegacyProxyServices[g]
		if len(services) == 0 || (g != "native" && len(services) != 1) {
			return fmt.Errorf("invalid proxy service group %s", g)
		}
		for i, id := range services {
			if !platformScope(c.TransportServices[id].Namespace) || slices.Contains(services[:i], id) {
				return fmt.Errorf("invalid legacy proxy Service %s", id)
			}
		}
	}
	names := map[string]bool{}
	for group, rows := range c.TransportFlows {
		if !slices.Contains([]string{"platform", "tenant", "special"}, group) {
			return fmt.Errorf("unknown transport group %s", group)
		}
		for _, r := range rows {
			w, s := c.TransportWorkloads[r.Caller], c.TransportServices[r.Target]
			if !dns(r.Name) || names[r.Name] || w.Namespace == "" || s.Namespace == "" || (r.DirectTarget != "" && (c.TransportServices[r.DirectTarget].Namespace == "" || r.LegacyOnly)) {
				return fmt.Errorf("invalid transport flow %s", r.Name)
			}
			if group != "tenant" && (strings.HasPrefix(w.Namespace, "tenant-") || strings.HasPrefix(s.Namespace, "tenant-") || r.DirectTarget != "" || r.LegacyOnly) {
				return fmt.Errorf("tenant scope in platform flow %s", r.Name)
			}
			if !slices.Contains([]string{"native", "proxy", "native-and-proxy"}, r.Forwarding) || (r.Unmeshed && r.Forwarding != "native") || (r.TargetLabels != nil && !validSelector(r.TargetLabels)) {
				return fmt.Errorf("invalid receiver transport for %s", r.Name)
			}
			for k, v := range r.TargetLabels {
				if existing, ok := s.Selector[k]; ok && existing != v {
					return fmt.Errorf("receiver selector conflicts with Service %s", r.Target)
				}
			}
			names[r.Name] = true
		}
	}
	for i, group := range [][]controlPeer{c.TransportAPIClients, c.TransportWebhooks} {
		seen := map[string]bool{}
		for _, r := range group {
			w := c.TransportWorkloads[r.Caller]
			if !dns(r.Name) || seen[r.Name] || w.Namespace == "" || strings.HasPrefix(w.Namespace, "tenant-") || (i == 0 && r.Port != 0) || (i == 1 && !port(r.Port)) {
				return fmt.Errorf("invalid control-plane peer %s", r.Name)
			}
			seen[r.Name] = true
		}
	}
	policies := map[string]bool{}
	for _, m := range c.Middleware {
		if !dns(m.Policy) || policies[m.Policy] || !dns(m.Service) || !port(m.Port) || !port(m.TargetPort) || (m.NamedTarget != "" && len(validation.IsValidPortName(m.NamedTarget)) != 0) {
			return fmt.Errorf("invalid middleware Service %s", m.Service)
		}
		policies[m.Policy] = true
		for _, p := range m.Callers {
			if !dns(p.Flow) || names[p.Flow] || !platformScope(p.Namespace) || !validSelector(map[string]string{p.Label: p.Value}) {
				return fmt.Errorf("invalid middleware peer %s", p.Flow)
			}
			names[p.Flow] = true
		}
	}
	return nil
}

func TransportFlows(group string, direct bool) []TransportFlow {
	var out []TransportFlow
	for _, f := range current().TransportFlows[group] {
		if direct {
			if f.LegacyOnly {
				continue
			}
			if f.DirectTarget != "" {
				f.Target = f.DirectTarget
				f.Name = "direct-" + f.Name
			}
		}
		w, s := current().TransportWorkloads[f.Caller], current().TransportServices[f.Target]
		w.Selector = maps.Clone(w.Selector)
		s.Selector = maps.Clone(s.Selector)
		out = append(out, TransportFlow{f.Name, w, s})
	}
	return out
}

type ControlPeer struct {
	Name string
	Workload
	Port int32
}

func controlPeers(rows []controlPeer) []ControlPeer {
	out := make([]ControlPeer, 0, len(rows))
	for _, r := range rows {
		w := current().TransportWorkloads[r.Caller]
		w.Selector = maps.Clone(w.Selector)
		out = append(out, ControlPeer{r.Name, w, r.Port})
	}
	return out
}
func APIClients() []ControlPeer { return controlPeers(current().TransportAPIClients) }
func Webhooks() []ControlPeer   { return controlPeers(current().TransportWebhooks) }
func Middleware() []MiddlewareService {
	out := slices.Clone(current().Middleware)
	for i := range out {
		out[i].Callers = slices.Clone(out[i].Callers)
	}
	return out
}

func LegacyProxyServices(group string) []Service {
	var services []Service
	for _, key := range current().LegacyProxyServices[group] {
		s := current().TransportServices[key]
		s.Selector = maps.Clone(s.Selector)
		services = append(services, s)
	}
	return services
}

type forwardingIndex struct {
	flows  map[string]ForwardingOptions
	native map[string]bool
}

var forwarding = Derived(func() forwardingIndex {
	flows := map[string]ForwardingOptions{}
	native := map[string]bool{}
	for _, p := range current().NativeIngressPolicies {
		native[p] = true
	}
	for _, group := range current().TransportFlows {
		for _, r := range group {
			flows[r.Name] = r.ForwardingOptions
			if r.NativeIngress {
				native["olares-platform-"+r.Name+"-ingress"] = true
			}
			if r.DirectTarget != "" {
				flows["direct-"+r.Name] = ForwardingOptions{Forwarding: "proxy"}
			}
		}
	}
	for _, s := range current().Middleware {
		for _, c := range s.Callers {
			flows[c.Flow] = ForwardingOptions{Forwarding: "native", NativeIngress: true}
			native["olares-platform-"+c.Flow+"-ingress"] = true
		}
	}
	return forwardingIndex{flows, native}
})

func FlowForwarding(name string) ForwardingOptions {
	f := forwarding().flows[name]
	f.TargetLabels = maps.Clone(f.TargetLabels)
	return f
}
func NativeIngressAllowed(policy string) bool { return forwarding().native[policy] }

// WorkloadSelector returns an independent copy for binding to a live mesh peer.
func WorkloadSelector(name string) map[string]string {
	return maps.Clone(current().TransportWorkloads[name].Selector)
}
