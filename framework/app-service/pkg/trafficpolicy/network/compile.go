package network

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	route "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
)

const (
	ControlNamespace = "os-app-access"
	Executor         = "olares-traffic-policy-controller"
	ScopeLabel       = "access.olares.io/network-uid"
	InstallationKey  = "access.olares.io/network-installation"
	TemplateKey      = "access.olares.io/network-templates"
	RouteKey         = "access.olares.io/network-routes"
	ManagedBy        = "app.kubernetes.io/managed-by"
)

type Inputs struct {
	wizard      *net.NetworkPolicy
	direct      []directTarget
	Namespace   *core.Namespace
	Tunnels     []string
	NodeHosts   []string
	References  []string
	Routes      map[string]string
	ProxyRoutes map[string]string
	Gateway     bool
	EntryHosts  []string
	Callers     map[string][]string
	Isolate     bool
	JWKS        int32
}

func Tunnels(list *core.NodeList) ([]string, error) {
	if list == nil || list.Continue != "" {
		return nil, fmt.Errorf("partial node inventory")
	}
	var out []string
	for _, node := range list.Items {
		if node.DeletionTimestamp != nil {
			continue
		}
		s, ok := node.Annotations["projectcalico.org/IPv4IPIPTunnelAddr"]
		if !ok {
			continue
		}
		ip, err := netip.ParseAddr(s)
		if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
			return nil, fmt.Errorf("invalid tunnel for node %s", node.Name)
		}
		out = append(out, ip.String()+"/32")
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func target(in Inputs) ([]string, error) {
	ns := in.Namespace
	l := ns.Labels
	owner := l[security.NamespaceOwnerLabel]
	if owner != "" && len(validation.IsDNS1123Label(owner)) > 0 {
		return nil, fmt.Errorf("invalid namespace owner")
	}
	switch {
	case ns.Name == security.MeshControlPlaneNamespace:
		return []string{"others-np"}, nil
	case security.IsUnderLayerNamespace(ns.Name):
		return []string{"underlayer-system-np"}, nil
	case ns.Name == "os-platform":
		return []string{"os-system-np", "system-provider-np", "system-middleware-np", "opentelemetry-collector-np",
			"desktop-citus", "desktop-nats", "desktop-kvrocks", "jfsnotify-kvrocks"}, nil
	case security.IsOSSystemNamespace(ns.Name):
		return []string{"os-system-np", "files-np", "system-provider-np", "system-middleware-np", "opentelemetry-collector-np"}, nil
	case security.IsOSProtectedNamespace(ns.Name):
		// A third injected workload must remain isolated even if it matches
		// neither of the receiver-specific transport grants.
		return []string{"os-protected-np", "system-provider-np", "others-np"}, nil
	case security.IsOSNetworkNamespace(ns.Name):
		return []string{"os-network-np"}, nil
	case security.IsUserSpaceNamespaces(ns.Name), security.IsUserSystemNamespaces(ns.Name):
		_, user := security.IsUserInternalNamespaces(ns.Name)
		if user != owner || owner == "" {
			return nil, fmt.Errorf("tenant owner mismatch")
		}
		if security.IsUserSpaceNamespaces(ns.Name) {
			return []string{"user-space-np"}, nil
		}
		return []string{"user-system-np"}, nil
	case l[security.NamespaceMiddlewareLabel] == "true":
		return []string{"middleware-np"}, nil
	case l[constants.AppSharedLabel] == constants.AppSharedTrue:
		if owner == "" {
			return nil, fmt.Errorf("shared namespace has no verified owner")
		}
		return []string{"app-np", "shared-np", "system-provider-np", "shared-entrance-np"}, nil
	case owner != "":
		return []string{"app-np"}, nil
	case l[security.NamespaceSharedLabel] == "true":
		return []string{"shared-np", "system-provider-np", "shared-entrance-np"}, nil
	default:
		return []string{"others-np"}, nil
	}
}

// Mesh transport is namespaced. The protected namespace keeps separate source
// sets for its two receivers. Underlay and the control plane are not workloads.
func meshNamespace(ns *core.Namespace) bool {
	if isInfrastructure(ns.Name) {
		return security.IsOSSystemNamespace(ns.Name) || ns.Name == "os-gateway" || ns.Name == "os-protected"
	}
	return !security.IsUserSystemNamespaces(ns.Name) && (security.IsUserSpaceNamespaces(ns.Name) ||
		ns.Labels[security.NamespaceOwnerLabel] != "" || ns.Labels[security.NamespaceSharedLabel] == "true" || ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue)
}

// Pods of one application, tenant or middleware namespace trust each other.
// Platform namespaces host unrelated components and stay isolated internally.
func trustsNamespace(ns *core.Namespace) bool {
	return !isInfrastructure(ns.Name) && (meshNamespace(ns) || ns.Labels[security.NamespaceMiddlewareLabel] == "true")
}

// Kubernetes unions every matching ingress grant. Apply the exclusion last,
// including to adopted Helm specs, route-derived rules and tunnel peers.
func partitionIngress(p *net.NetworkPolicy, ns *core.Namespace) {
	if !meshNamespace(ns) || len(p.Spec.Ingress) == 0 {
		return
	}
	switch p.Name {
	case wizardPolicy, "mesh-inbound", "integration-mesh-inbound", "infisical-mesh-inbound",
		"entry-l4", KeysIngress, "files-np", SameNamespace:
		// Explicit transport, TLS listeners, SMB and intra-namespace traffic only.
		return
	}
	// Never leave a legacy direct grant for a stale unmeshed replica
	// while a shared namespace rolls over to mandatory injection.
	if ns.Annotations["linkerd.io/inject"] == "enabled" && ns.Annotations["config.linkerd.io/default-inbound-policy"] != "" && (ns.Labels[security.NamespaceSharedLabel] == "true" || ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue) {
		p.Spec.Ingress = nil
		return
	}
	p.Spec.PodSelector.MatchExpressions = append(p.Spec.PodSelector.MatchExpressions, meta.LabelSelectorRequirement{
		Key: "linkerd.io/control-plane-ns", Operator: meta.LabelSelectorOpNotIn, Values: []string{security.MeshControlPlaneNamespace},
	})
}

// Compile is pure. No live NP or metadata from a previous release is an input.
func (c *Catalog) Compile(in Inputs) ([]net.NetworkPolicy, error) {
	ns := in.Namespace
	if !active(ns) {
		return nil, fmt.Errorf("inactive namespace")
	}
	if in.Isolate {
		// The unbound fallback selects every pod and allows no ingress.
		base := c.policies["others-np"]
		np := base.DeepCopy()
		np.Namespace = ns.Name
		if err := c.stamp(np, ns); err != nil {
			return nil, err
		}
		return []net.NetworkPolicy{*np}, nil
	}
	keys, err := target(in)
	if err != nil {
		return nil, err
	}
	var out []net.NetworkPolicy
	// Only enrolled platform and user workloads participate in this mesh.
	if meshNamespace(ns) && ns.Name != "os-protected" {
		transport := c.policies["mesh-inbound"]
		transport.Namespace = ns.Name
		out = append(out, *transport.DeepCopy())
	}
	// The protected namespace also contains unmeshed infrastructure.
	// Limit transport to the receiving proxies and their actual callers.
	if ns.Name == "os-protected" {
		out = append(out, c.protectedIngress()...)
	}
	if trustsNamespace(ns) {
		for _, k := range []string{"others-np", SameNamespace} {
			p := c.policies[k]
			p.Namespace = ns.Name
			out = append(out, *p.DeepCopy())
		}
	}
	for i, k := range keys {
		base := c.policies[k]
		p := base.DeepCopy()
		p.Namespace = ns.Name
		if err := bind(p, in, i == 0); err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	fixed, err := c.fixed(ns.Name, in.JWKS)
	if err != nil {
		return nil, err
	}
	out = append(out, fixed...)
	if ns.Name == security.MeshControlPlaneNamespace {
		out = append(out, meshWebhooks(in))
	}
	if in.Gateway && ns.Name == "os-gateway" {
		if len(in.EntryHosts) > 0 {
			entry, err := access.EntryIngress(in.EntryHosts)
			if err != nil {
				return nil, err
			}
			out = append(out, entry)
		}
		base := c.policies[GatewayIngress]
		p := *base.DeepCopy()
		p.Namespace = ns.Name
		for _, owner := range slices.Sorted(maps.Keys(in.Callers)) {
			names := in.Callers[owner]
			if owner == "" || len(names) == 0 {
				return nil, fmt.Errorf("empty gateway caller")
			}
			p.Spec.Ingress[0].From = append(p.Spec.Ingress[0].From, net.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{
				MatchLabels:      map[string]string{security.NamespaceOwnerLabel: owner},
				MatchExpressions: []meta.LabelSelectorRequirement{{Key: core.LabelMetadataName, Operator: meta.LabelSelectorOpIn, Values: slices.Clone(names)}},
			}})
		}
		addTunnels(&p, in.Tunnels)
		out = append(out, p)
	}
	for _, k := range []string{UpstreamIngress, ProxyIngress} {
		refs := in.Routes
		if k == ProxyIngress {
			if ns.Labels[security.NamespaceSharedLabel] != "true" {
				continue
			}
			refs = in.ProxyRoutes
		}
		if len(refs) == 0 {
			continue
		}
		annotations, err := routeAnnotations(refs)
		if err != nil {
			return nil, err
		}
		p := c.policies[k]
		p.Namespace = ns.Name
		p.Annotations = annotations
		out = append(out, p)
	}
	if in.wizard != nil {
		out = append(out, *in.wizard)
	}
	for i := range out {
		partitionIngress(&out[i], ns)
	}
	// Keep verified L4 grants separate from legacy and mesh-wide rules.
	if len(in.direct) > 0 && len(in.EntryHosts) > 0 {
		peers, err := access.EntryPeers(in.EntryHosts)
		if err != nil {
			return nil, err
		}
		for _, t := range in.direct {
			out = append(out, t.policy(ns.Name, peers))
		}
	}
	for i := range out {
		p := &out[i]
		if err := validateSpec(p); err != nil {
			return nil, fmt.Errorf("compile %s: %w", p.Name, err)
		}
		if err := c.stamp(p, ns); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// K3s can reach admission endpoints from node or Calico tunnel addresses.
// Bind only the serving containers' named ports, never Service port 443.
func meshWebhooks(in Inputs) net.NetworkPolicy {
	p := net.NetworkPolicy{
		ObjectMeta: meta.ObjectMeta{Name: "mesh-webhooks", Namespace: security.MeshControlPlaneNamespace},
		Spec: net.NetworkPolicySpec{
			PolicyTypes: []net.PolicyType{net.PolicyTypeIngress},
			PodSelector: meta.LabelSelector{
				MatchLabels: map[string]string{"linkerd.io/control-plane-ns": security.MeshControlPlaneNamespace},
				MatchExpressions: []meta.LabelSelectorRequirement{{
					Key: "linkerd.io/control-plane-component", Operator: meta.LabelSelectorOpIn,
					Values: []string{"proxy-injector", "destination"},
				}},
			},
		},
	}
	peers := hostPeers(slices.Concat(in.NodeHosts, in.Tunnels))
	if len(peers) > 0 {
		rule := net.NetworkPolicyIngressRule{From: peers}
		for _, name := range []string{"proxy-injector", "sp-validator", "policy-https"} {
			rule.Ports = append(rule.Ports, net.NetworkPolicyPort{Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(intstr.FromString(name))})
		}
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{rule}
	}
	return p
}

func hostPeers(cidrs []string) []net.NetworkPolicyPeer {
	var peers []net.NetworkPolicyPeer
	for _, s := range cidrs {
		peers = append(peers, net.NetworkPolicyPeer{IPBlock: &net.IPBlock{CIDR: s}})
	}
	return peers
}

func addTunnels(p *net.NetworkPolicy, cidrs []string) {
	if peers := hostPeers(cidrs); len(peers) > 0 {
		p.Spec.Ingress = append(p.Spec.Ingress, net.NetworkPolicyIngressRule{From: peers})
	}
}

func bind(p *net.NetworkPolicy, in Inputs, main bool) error {
	l := in.Namespace.Labels
	v3 := l[constants.AppSharedLabel] == constants.AppSharedTrue
	if v3 && (p.Name == "app-np" || p.Name == "shared-np") {
		p.Spec.PodSelector.MatchExpressions = append(p.Spec.PodSelector.MatchExpressions, meta.LabelSelectorRequirement{Key: constants.AppSharedEntrancesLabel, Operator: meta.LabelSelectorOpNotIn, Values: []string{"true"}})
	}
	if !main {
		if p.Name == "shared-entrance-np" {
			addTunnels(p, in.Tunnels)
		}
		return nil
	}
	if p.Name == "middleware-np" || in.Namespace.Name == security.MeshControlPlaneNamespace {
		return nil
	}
	if len(p.Spec.Ingress) == 0 {
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{{}}
	}
	first := &p.Spec.Ingress[0]
	for _, peer := range first.From {
		if peer.NamespaceSelector == nil {
			continue
		}
		labels := peer.NamespaceSelector.MatchLabels
		if _, ok := labels[security.NamespaceOwnerLabel]; !ok {
			continue
		}
		if l[security.NamespaceOwnerLabel] == "" {
			return fmt.Errorf("empty tenant selector")
		}
		labels[security.NamespaceOwnerLabel] = l[security.NamespaceOwnerLabel]
	}
	add := func(k, v string) {
		first.From = append(first.From, net.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{MatchLabels: map[string]string{k: v}}})
	}
	add(core.LabelMetadataName, p.Namespace)
	if !v3 && (p.Name == "app-np" || p.Name == "shared-np") {
		refs := slices.Clone(in.References)
		slices.Sort(refs)
		for _, ref := range slices.Compact(refs) {
			key := constants.ApplicationClusterDep
			if strings.HasSuffix(ref, ".*") {
				key = constants.ApplicationGroupClusterDep
				ref = strings.TrimSuffix(ref, ".*")
			}
			if ref == "" || len(validation.IsValidLabelValue(ref)) != 0 {
				return fmt.Errorf("invalid dependency")
			}
			add(key, ref)
		}
	}
	if p.Name != "os-protected-np" && p.Name != "others-np" {
		addTunnels(p, in.Tunnels)
	}
	return nil
}

// RouteEvidence binds readiness to the route generation and the backend's
// actual service identity/ports, including a Service replaced under the same name.
func RouteEvidence(r *route.SharedRouteRegistry, svc *core.Service) (string, bool) {
	ref := r.Spec.Upstream
	ns := ref.ServiceNamespace
	if ns == "" {
		ns = r.Namespace
	}
	if r.UID == "" || r.DeletionTimestamp != nil || len(r.Spec.HostPatterns) == 0 || r.Spec.RouteMode != "" && r.Spec.RouteMode != route.RouteModeGateway ||
		svc == nil || svc.UID == "" || svc.DeletionTimestamp != nil || svc.Namespace != ns || svc.Name != ref.ServiceName || svc.Spec.Type == core.ServiceTypeExternalName || ref.Port != 0 && ref.PortName != "" {
		return "", false
	}
	for _, port := range svc.Spec.Ports {
		if (port.Protocol == "" || port.Protocol == core.ProtocolTCP) && port.Port > 0 && (ref.PortName == "" || ref.PortName == port.Name) && (ref.Port == 0 || ref.Port == port.Port) {
			return digest([]any{r.UID, r.Generation, r.Spec, svc.UID, svc.Spec.Selector, port}), true
		}
	}
	return "", false
}
