package network

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

type selector = map[string]string

var (
	proxy     = selector{meshLabel: "os-mesh"}
	gateway   = selector{"gateway.envoyproxy.io/owning-gateway-name": "app-gateway", "gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway", "app.kubernetes.io/component": "proxy", "app.kubernetes.io/managed-by": "envoy-gateway"}
	desktop   = selector{"app": "olares-app", "io.bytetrade.app": "true", meshLabel: "os-mesh", "linkerd.io/proxy-deployment": "olares-app-deployment"}
	headscale = selector{"app": "headscale"}
	citus     = selector{constants.AppMiddlewareLabel: "true", "app": "citus", "app.kubernetes.io/name": "citus"}
	kv        = selector{constants.AppMiddlewareLabel: "true", "app": "kvrocks", "app.kubernetes.io/name": "kvrocks"}
	nats      = selector{constants.AppMiddlewareLabel: "true", "app.kubernetes.io/name": "nats", "app.kubernetes.io/instance": "nats", "app.kubernetes.io/component": "nats"}
)

func meshed(m selector) selector {
	s := maps.Clone(m)
	s[meshLabel] = "os-mesh"
	return s
}

type path struct {
	source, target string
	from, to       selector
	ports          []int32
}

// Keep grant names, chart selectors and ports together. None come from an application request.
var paths = map[string]path{
	"citus":                             {"user-space", "os-platform", desktop, citus, []int32{5432}},
	"kvrocks":                           {"user-space", "os-platform", desktop, kv, []int32{6666}},
	"jfsnotify-kvrocks":                 {"user-system", "os-platform", selector{"app": "jfsnotify-proxy"}, kv, []int32{6666}},
	"nats":                              {"user-space", "os-platform", desktop, nats, []int32{4222}},
	"files-np":                          {"user-space", "os-framework", selector{"tier": "bfl"}, selector{"app": "files"}, []int32{445}},
	"allow-app-gateway-caller-jwt-jwks": {"os-gateway", "os-framework", meshed(gateway), selector{"tier": "app-service"}, []int32{8444}},
	"allow-shared-observer":             {"shared", "os-framework", meshed(selector{"access.olares.io/shared-receiver": "true"}), selector{"tier": "app-admission"}, []int32{6081}},
	"headscale-desktop":                 {"user-space", "os-network", desktop, headscale, []int32{8080}},
	"headscale-vault":                   {"os-framework", "os-network", selector{"app": "vault-server"}, headscale, []int32{9000}},
	"headscale-management":              {"os-framework", "os-network", selector{"tier": "app-service"}, headscale, []int32{8001, 8002}},
	"headscale-postgres":                {"os-network", "os-platform", headscale, citus, []int32{5432}},
	"headscale-nats":                    {"os-network", "os-platform", headscale, nats, []int32{4222}},
	"headscale-token-verify":            {"os-network", "os-framework", headscale, meshed(selector{"app": "authelia-backend"}), []int32{9091}},
	"zot-token-verify":                  {"os-platform", "os-framework", selector{"app": "zot"}, meshed(selector{"app": "authelia-backend"}), []int32{9091}},
	"headscale-lldap":                   {"os-network", "os-platform", headscale, selector{"app": "lldap"}, []int32{17171}},
	"zot-from-l4-gateway":               {"os-network", "os-platform", selector{"app": "l4-bfl-proxy"}, selector{"app": "zot"}, []int32{5000, 8080}},
	"entry-l4":                          {"os-network", "os-gateway", selector{"app": "l4-bfl-proxy"}, meshed(gateway), []int32{8443, 9444}},

	"integration-bfl":       {"user-space", "os-protected", meshed(selector{"tier": "bfl"}), meshed(selector{"app": "integration-api"}), []int32{4143}},
	"integration-files":     {"os-framework", "os-protected", meshed(selector{"app": "files"}), meshed(selector{"app": "integration-api"}), []int32{4143}},
	"integration-backup":    {"os-framework", "os-protected", meshed(selector{"tier": "backup"}), meshed(selector{"app": "integration-api"}), []int32{4143}},
	"integration-desktop":   {"user-space", "os-protected", desktop, meshed(selector{"app": "integration-api"}), []int32{4143}},
	"integration-download":  {"os-framework", "os-protected", meshed(selector{"app": "download"}), meshed(selector{"app": "integration-api"}), []int32{4143}},
	"integration-search":    {"os-framework", "os-protected", meshed(selector{"app": "search3"}), meshed(selector{"app": "integration-api"}), []int32{4143}},
	"integration-app":       {"application", "os-protected", proxy, meshed(selector{"app": "integration-api"}), []int32{4143}},
	"integration-shared":    {"shared", "os-protected", proxy, meshed(selector{"app": "integration-api"}), []int32{4143}},
	"infisical-gateway":     {"os-gateway", "os-protected", meshed(gateway), meshed(selector{"app": "infisical"}), []int32{4143}},
	"infisical-integration": {"os-protected", "os-protected", meshed(selector{"app": "integration-api"}), meshed(selector{"app": "infisical"}), []int32{4143}},
	"infisical-desktop":     {"user-space", "os-protected", desktop, meshed(selector{"app": "infisical"}), []int32{4143}},
	"infisical-events":      {"os-framework", "os-protected", meshed(selector{"app": "tapr-sysevent"}), meshed(selector{"app": "infisical"}), []int32{4143}},
	"mesh-control":          {"enrolled", "os-mesh", proxy, proxy, []int32{4143}},
	"mesh-inbound":          {"enrolled", "mesh", proxy, proxy, []int32{4143}},
}

// BaselineServices selects only fixed system transports. The controller
// rebinds each selected namespace UID before resolving selectors and ports.
func BaselineServices(target, source string) []string {
	tenant := strings.HasPrefix(source, "user-space-")
	if strings.HasPrefix(target, "user-space-") {
		if source == target || source == "os-gateway" || source == "os-framework" {
			return []string{"mesh-inbound"}
		}
		return nil
	}
	if tenant {
		source = "user-space"
	} else if !platform(source) {
		return nil
	}
	var services []string
	for name, path := range paths {
		if path.source == source && path.target == target {
			services = append(services, name)
		}
	}
	switch target {
	case "os-mesh":
		if source != "os-network" {
			services = append(services, "mesh-control")
		}
	case "os-gateway":
		if source != "os-network" && source != "os-mesh" {
			services = append(services, "mesh-inbound")
		}
	case "os-framework":
		switch source {
		case "os-gateway", "user-space", "os-framework", "os-platform", "os-protected":
			services = append(services, "mesh-inbound")
		}
	case "os-platform":
		if source == "os-platform" || source == "os-framework" || source == "user-space" {
			services = append(services, "mesh-inbound")
		}
	}
	slices.Sort(services)
	return services
}

func role(b Binding) string {
	if platform(b.Namespace.Name) {
		return b.Namespace.Name
	}
	switch b.Namespace.Name {
	case "user-space-" + b.Owner:
		return "user-space"
	case "user-system-" + b.Owner:
		return "user-system"
	}
	if b.Namespace.Labels[constants.AppSharedLabel] == "true" {
		return "shared"
	}
	return "application"
}

func resolve(key string, src, dst Binding) (path, error) {
	r, ok := paths[key]
	if !ok || (r.source != "enrolled" && r.source != role(src)) {
		return path{}, fmt.Errorf("unknown dependency or source for %q", key)
	}
	if key == "mesh-inbound" {
		switch role(dst) {
		case "os-framework":
			if src.Owner != "" && role(src) != "user-space" && (role(src) != "shared" || !SharedProviderCaller(src.Namespace)) {
				return path{}, fmt.Errorf("unverified provider caller %s", src.Namespace.Name)
			}
		case "os-platform", "os-gateway", "user-space", "shared", "application":
		default:
			return path{}, fmt.Errorf("dedicated transport selector required")
		}
		if src.Owner != "" && dst.Owner != "" && src.Owner != dst.Owner {
			return path{}, fmt.Errorf("cross-tenant transport")
		}
	} else if r.target != role(dst) {
		return path{}, fmt.Errorf("wrong receiver for %s", key)
	}
	return r, nil
}

func namedPorts(names ...string) []net.NetworkPolicyPort {
	var out []net.NetworkPolicyPort
	for _, name := range names {
		out = append(out, net.NetworkPolicyPort{Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(intstr.FromString(name))})
	}
	return out
}

func peer(b Binding, pods selector) net.NetworkPolicyPeer {
	ns := b.Namespace
	m := selector{core.LabelMetadataName: ns.Name, ScopeLabel: string(b.UID)}
	if b.Owner != "" {
		m[ownerLabel] = b.Owner
	}
	if t := ns.Labels[typeLabel]; t != "" {
		m[typeLabel] = t
	}
	return net.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{MatchLabels: m}, PodSelector: &meta.LabelSelector{MatchLabels: maps.Clone(pods)}}
}

// SharedProviderCaller narrows an enrolled workload to a shared Mesh caller.
// The Provider still checks the original service account and API permission.
func SharedProviderCaller(ns *core.Namespace) bool {
	return ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue &&
		ns.Labels[security.NamespaceSharedLabel] == "true" && ns.Labels[security.NamespaceInClusterCallerLabel] == "true" &&
		ns.Labels[constants.ApplicationNameLabel] != "" && ns.Labels[ownerLabel] != "" &&
		ns.Labels[constants.ApplicationInstallUserLabel] == ns.Labels[ownerLabel]
}

func providerPeer(b Binding) net.NetworkPolicyPeer {
	p := peer(b, sharedAppProxies(b))
	for _, key := range []string{constants.AppSharedLabel, security.NamespaceSharedLabel, security.NamespaceInClusterCallerLabel, constants.ApplicationNameLabel, constants.ApplicationInstallUserLabel} {
		p.NamespaceSelector.MatchLabels[key] = b.Namespace.Labels[key]
	}
	return p
}

func dependencies(dst Binding, deps []Dependency) ([]net.NetworkPolicy, error) {
	seen := map[string]Binding{dst.Namespace.Name: dst}
	groups := map[string]map[string]Binding{}
	for _, d := range deps {
		// Accept the previous inventory during an in-place controller upgrade.
		if d.Service == "gateway-caller" && dst.Namespace.Name == "os-gateway" {
			d.Service = "mesh-inbound"
		}
		if !d.Source.verified() {
			return nil, fmt.Errorf("unbound dependency")
		}
		ns := d.Source.Namespace
		if prev, ok := seen[ns.Name]; ok && (prev.UID != ns.UID || prev.Namespace.ResourceVersion != ns.ResourceVersion || prev.Owner != d.Source.Owner || role(prev) != role(d.Source)) {
			return nil, fmt.Errorf("mixed namespace generations")
		}
		seen[ns.Name] = d.Source
		if _, err := resolve(d.Service, d.Source, dst); err != nil {
			return nil, err
		}
		if groups[d.Service] == nil {
			groups[d.Service] = map[string]Binding{}
		}
		groups[d.Service][ns.Name] = d.Source
	}
	var out []net.NetworkPolicy
	// Named TCP ports resolve on the destination Pod. Each protected
	// receiver declares only its own alias for the Linkerd listener.
	protected := -1
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		group := groups[key]
		path := paths[key]
		// Bound serialized object size independently of the number of installations.
		i := 0
		size := 256
		if key == "mesh-inbound" {
			size = len(group)
		}
		for names := range slices.Chunk(slices.Sorted(maps.Keys(group)), size) {
			name := key
			if i > 0 {
				name = fmt.Sprintf("%s-%d", key, i)
			}
			i++
			p := policy(dst.Namespace, name, maps.Clone(path.to))
			if path.to[meshLabel] == "" && key != "files-np" {
				unmeshed(&p)
			}
			rule := net.NetworkPolicyIngressRule{}
			for _, number := range path.ports {
				rule.Ports = append(rule.Ports, port(core.ProtocolTCP, number))
			}
			if key == "mesh-control" {
				p.Spec.PodSelector.MatchExpressions = []meta.LabelSelectorRequirement{{Key: "linkerd.io/control-plane-component", Operator: meta.LabelSelectorOpIn, Values: []string{"identity", "destination"}}}
				rule.Ports = append(rule.Ports, namedPorts("ident-grpc", "dest-grpc", "policy-grpc")...)
			}
			// Named ports restrict these callers to one receiver's proxy.
			// Never add them to the namespace-wide numeric 4143 rule.
			var restricted net.NetworkPolicyIngressRule
			var alias string
			for _, name := range names {
				src := group[name]
				switch {
				case key == "mesh-inbound" && dst.Namespace.Name == "os-platform" && role(src) == "user-space":
					alias = "middleware-in"
					restricted.From = append(restricted.From, peer(src, desktop))
				case key == "mesh-inbound" && dst.Namespace.Name == "os-framework" && role(src) == "shared":
					alias = "provider-in"
					restricted.From = append(restricted.From, providerPeer(src))
				default:
					rule.From = append(rule.From, peer(src, path.from))
				}
			}
			if path.target == "os-protected" {
				switch path.to["app"] {
				case "integration-api":
					rule.Ports = namedPorts("integration-in")
				case "infisical":
					rule.Ports = namedPorts("infisical-in")
				default:
					return nil, fmt.Errorf("unknown protected receiver")
				}
				if protected >= 0 {
					out[protected].Spec.Ingress = append(out[protected].Spec.Ingress, rule)
					continue
				}
				protected = len(out)
				p = policy(dst.Namespace, "mesh-inbound", maps.Clone(proxy))
				p.Spec.PodSelector.MatchExpressions = []meta.LabelSelectorRequirement{{Key: "app", Operator: meta.LabelSelectorOpIn, Values: []string{"integration-api", "infisical"}}}
			}
			if len(rule.From) > 0 {
				p.Spec.Ingress = []net.NetworkPolicyIngressRule{rule}
			}
			if len(restricted.From) > 0 {
				restricted.Ports = namedPorts(alias)
				p.Spec.Ingress = append(p.Spec.Ingress, restricted)
			}
			out = append(out, p)
		}
	}
	return out, nil
}
