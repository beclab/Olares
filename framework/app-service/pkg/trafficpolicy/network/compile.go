// Package network computes ingress policies from a verified installation snapshot.
package network

import (
	"cmp"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
)

const (
	ownerLabel = "bytetrade.io/ns-owner"
	typeLabel  = "bytetrade.io/ns-type"
)

// Binding pairs the current namespace with independently verified ownership.
// The caller must protect the selectors and recheck UIDs before publication.
// NetworkPolicy cannot select a namespace by UID.
type Binding struct {
	Namespace *core.Namespace
	UID       types.UID
	Owner     string // Empty for platform namespaces.
}

// A Workload is resolved from the installed controller and its Pod template.
// The caller verifies exclusive ownership of its selector in the namespace.
type Workload struct {
	App                       string
	InstallUID, ControllerUID types.UID
	Selector                  map[string]string
}

type AppPort struct {
	From, To Workload
	Protocol core.Protocol
	Port     int32
}

type State uint8

const (
	Pending          State = iota // No publication or pruning while caches are incomplete.
	InitialIsolation              // Only for a new namespace without any current grants.
	Complete
	Revoked // An authoritative withdrawal of all grants.
)

// Dependency names a platform service, not a user-supplied selector or port.
type Dependency struct {
	Source  Binding
	Service string
}

// Inputs describe one managed namespace. Callers supply only verified internal
// listeners, dependencies and node addresses, never rules from a live policy.
type Inputs struct {
	Workload     *WorkloadScope
	Target       Binding
	Internal     []AppPort
	State        State
	Dependencies []Dependency
	Nodes        *core.NodeList
	Wizard       *Bootstrap
	WebhookHosts []netip.Addr
	ProbeHosts   []netip.Addr
}

// Compile returns a fresh, ordered ingress baseline. Isolation alone requires
// only a verified namespace UID. A failed compilation is not a deletion plan.
func Compile(in Inputs) ([]net.NetworkPolicy, error) {
	ns := in.Target.Namespace
	if !active(ns) || in.Target.UID != ns.UID || excluded(ns.Name) {
		return nil, fmt.Errorf("inactive, unmanaged or replaced namespace")
	}
	// Keep DNS, certificate jobs and other egress outside the ingress baseline.
	out := []net.NetworkPolicy{policy(ns, "others-np", nil)}
	empty := len(in.Internal)+len(in.Dependencies)+len(in.WebhookHosts)+len(in.ProbeHosts) == 0 && in.Wizard == nil && in.Workload == nil
	// These two installations have no receiver or tenant dependencies.
	if ns.Name == "os-app-access" || ns.Name == "os-gpu" {
		if !empty || in.State != Complete || in.Target.Owner != "" || ns.Labels[ownerLabel] != "" || ns.Labels[ScopeLabel] != string(ns.UID) {
			return nil, fmt.Errorf("invalid infrastructure scope")
		}
		if ns.Name == "os-app-access" {
			if ns.Annotations["access.olares.io/controller-owner"] != Executor || ns.Annotations["access.olares.io/network-installation"] != string(ns.UID) || ns.Labels["access.olares.io/managed"] != "true" {
				return nil, fmt.Errorf("unverified controller namespace")
			}
			return out, nil
		}
		if ns.Labels["app.kubernetes.io/managed-by"] != "Helm" || ns.Annotations["meta.helm.sh/release-name"] != "hami" || ns.Annotations["meta.helm.sh/release-namespace"] != "kube-system" {
			return nil, fmt.Errorf("unverified GPU release")
		}
		// The public GPU scheduler listens only on the in-cluster WebSocket port.
		p := policy(ns, "gpu-scheduler", selector{"name": "gpu-scheduler"})
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{{NamespaceSelector: &meta.LabelSelector{}}}, Ports: []net.NetworkPolicyPort{port(core.ProtocolTCP, 6000)}}}
		return append(out, p), nil
	}
	switch in.State {
	case InitialIsolation, Revoked:
		if !empty {
			return nil, fmt.Errorf("isolation conflicts with grants")
		}
		return out, nil
	case Complete:
		if empty {
			return nil, fmt.Errorf("empty inventory requires explicit isolation or withdrawal")
		}
	default:
		return nil, fmt.Errorf("network inventory pending")
	}
	if !in.Target.verified() {
		return nil, fmt.Errorf("invalid target binding")
	}
	if in.Workload != nil {
		managed, err := workloadPolicies(in)
		if err != nil {
			return nil, err
		}
		out = append(out, managed...)
	}
	if SystemPeer(ns) {
		system, err := systemPolicies(ns, in.Nodes)
		if err != nil {
			return nil, err
		}
		out = append(out, system...)
	}
	if len(in.Internal) > 0 {
		if platform(ns.Name) {
			return nil, fmt.Errorf("unexpected application namespace")
		}
		grants, err := internal(in.Target, in.Internal)
		if err != nil {
			return nil, err
		}
		out = append(out, grants...)
	}
	grants, err := dependencies(in.Target, in.Dependencies)
	if err != nil {
		return nil, err
	}
	// An old os-platform release may still delete its chart resource during upgrade.
	for i := range grants {
		if grants[i].Name == "zot-from-l4-gateway" && SystemPeer(ns) {
			grants[i].Name = "zot-l4"
		}
	}
	out = append(out, grants...)
	if ns.Annotations["access.olares.io/network-installation"] != "" && (ns.Name == "os-protected" || ns.Name == "user-space-"+in.Target.Owner) && len(in.Dependencies) > 0 {
		direct, err := directPolicies(in)
		if err != nil {
			return nil, err
		}
		out = append(out, direct...)
	}
	if len(in.WebhookHosts)+len(in.ProbeHosts) > 0 || in.Wizard != nil {
		hosts, err := nodeRules(in)
		if err != nil {
			return nil, err
		}
		out = append(out, hosts...)
	}
	// Application gateway policies include this rule at construction so
	// the route controller can compare the complete transport contract.
	if ns.Annotations["access.olares.io/network-installation"] != "" && in.Workload == nil && ns.Name != "os-mesh" {
		n := slices.IndexFunc(out, func(p net.NetworkPolicy) bool { return p.Name == "mesh-inbound" })
		if n < 0 && len(in.Dependencies) > 0 && (SystemPeer(ns) || ns.Name == "os-protected" || ns.Name == "user-space-"+in.Target.Owner) {
			n = len(out)
			out = append(out, policy(ns, "mesh-inbound", maps.Clone(proxy)))
		}
		if n >= 0 {
			addMeshAPI(&out[n].Spec)
		}
	}
	return out, nil
}

const (
	ScopeLabel = "access.olares.io/network-uid"
	ManagedBy  = "app.kubernetes.io/managed-by"
	Executor   = "olares-traffic-policy-controller"
	meshLabel  = "linkerd.io/control-plane-ns"
)

// Platforms is the complete set supported by the baseline compiler.
func Platforms() []string {
	return []string{"os-framework", "os-platform", "os-network", "os-gateway", "os-mesh", "os-protected"}
}

func platform(name string) bool { return slices.Contains(Platforms(), name) }

func excluded(name string) bool {
	switch name {
	case "default", "kubekey-system", "kubesphere-controls-system", "kubesphere-monitoring-federated", "kubesphere-monitoring-system", "kubesphere-system":
		return true
	}
	return strings.HasPrefix(name, "kube-")
}

func (b Binding) verified() bool {
	ns := b.Namespace
	if !active(ns) || b.UID != ns.UID || ns.Name == "os-app-access" || ns.Name == "os-gpu" || excluded(ns.Name) || ns.Labels[ScopeLabel] != string(ns.UID) {
		return false
	}
	if !platform(ns.Name) {
		return b.owned()
	}
	l := ns.Labels
	role := l[typeLabel]
	return b.Owner == "" && l[ownerLabel] == "" && l[constants.ApplicationInstallUserLabel] == "" &&
		(role == "" || role == "system" || role == "platform" && (ns.Name == "os-mesh" || ns.Name == "os-gateway") || ns.Name == "os-protected" && role == "protected" || ns.Name == "os-network" && role == "network")
}

func active(ns *core.Namespace) bool {
	return ns != nil && ns.UID != "" && ns.DeletionTimestamp == nil &&
		ns.Status.Phase == core.NamespaceActive && len(validation.IsDNS1123Label(ns.Name)) == 0 &&
		ns.Labels[core.LabelMetadataName] == ns.Name && len(validation.IsValidLabelValue(string(ns.UID))) == 0
}

func (b Binding) owned() bool {
	ns := b.Namespace
	if len(validation.IsDNS1123Label(b.Owner)) != 0 || ns.Labels[ownerLabel] != b.Owner {
		return false
	}
	if installer := ns.Labels[constants.ApplicationInstallUserLabel]; installer != "" && installer != b.Owner {
		return false
	}
	switch {
	case strings.HasPrefix(ns.Name, "user-space-"):
		return ns.Name == "user-space-"+b.Owner && ns.Labels[typeLabel] == "user-space"
	case strings.HasPrefix(ns.Name, "user-system-"):
		return ns.Name == "user-system-"+b.Owner && ns.Labels[typeLabel] == "user-internal"
	}
	return ns.Labels[typeLabel] == "" || ns.Labels[typeLabel] == "user-internal" ||
		ns.Labels[typeLabel] == "system" && ns.Labels[constants.ApplicationNameLabel] != "" && ns.Labels[constants.ApplicationInstallUserLabel] == b.Owner
}

func policy(ns *core.Namespace, name string, pods map[string]string) net.NetworkPolicy {
	return net.NetworkPolicy{
		ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns.Name, Labels: map[string]string{ScopeLabel: string(ns.UID), ManagedBy: Executor}},
		Spec: net.NetworkPolicySpec{
			PodSelector: meta.LabelSelector{MatchLabels: pods},
			PolicyTypes: []net.PolicyType{net.PolicyTypeIngress},
		},
	}
}

func port(protocol core.Protocol, number int32) net.NetworkPolicyPort {
	return net.NetworkPolicyPort{Protocol: ptr.To(protocol), Port: ptr.To(intstr.FromInt32(number))}
}

func unmeshed(p *net.NetworkPolicy) {
	p.Spec.PodSelector.MatchExpressions = append(p.Spec.PodSelector.MatchExpressions, meta.LabelSelectorRequirement{
		Key: meshLabel, Operator: meta.LabelSelectorOpDoesNotExist,
	})
}

func (w Workload) valid(ns *core.Namespace) bool {
	if w.InstallUID == "" || w.ControllerUID == "" || len(validation.IsDNS1123Label(w.App)) != 0 || len(w.Selector) == 0 {
		return false
	}
	if registered := ns.Labels[constants.ApplicationNameLabel]; registered != "" && registered != w.App {
		return false
	}
	for k, v := range w.Selector {
		if v == "" || len(validation.IsQualifiedName(k)) > 0 || len(validation.IsValidLabelValue(v)) > 0 {
			return false
		}
	}
	return w.Selector[meshLabel] == "" && w.Selector[constants.AppSharedEntrancesLabel] != "true"
}

func privateSelector(ns *core.Namespace, w Workload) map[string]string {
	m := maps.Clone(w.Selector)
	if ns.Labels["bytetrade.io/ns-shared"] == "true" || ns.Labels[constants.AppSharedLabel] == "true" {
		m[constants.AppSharedEntrancesLabel] = "false"
	}
	return m
}

func internal(target Binding, listeners []AppPort) ([]net.NetworkPolicy, error) {
	ns := target.Namespace
	type pair struct{ from, to types.UID }
	groups := map[pair][]AppPort{}
	seen := map[types.UID]Workload{}
	for _, l := range listeners {
		if !l.From.valid(ns) || !l.To.valid(ns) || l.From.App != l.To.App || l.From.InstallUID != l.To.InstallUID ||
			(l.Protocol != core.ProtocolTCP && l.Protocol != core.ProtocolUDP && l.Protocol != core.ProtocolSCTP) || len(validation.IsValidPortNum(int(l.Port))) != 0 {
			return nil, fmt.Errorf("invalid internal listener")
		}
		for _, w := range []Workload{l.From, l.To} {
			if prev, ok := seen[w.ControllerUID]; ok && (prev.InstallUID != w.InstallUID || prev.App != w.App || !maps.Equal(prev.Selector, w.Selector)) {
				return nil, fmt.Errorf("conflicting workload identity")
			}
			seen[w.ControllerUID] = w
		}
		k := pair{l.From.ControllerUID, l.To.ControllerUID}
		groups[k] = append(groups[k], l)
	}
	var out []net.NetworkPolicy
	for k, ports := range groups {
		slices.SortFunc(ports, func(a, b AppPort) int {
			return cmp.Or(cmp.Compare(a.Protocol, b.Protocol), cmp.Compare(a.Port, b.Port))
		})
		name := "internal-" + string(k.from) + "." + string(k.to)
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return nil, fmt.Errorf("invalid workload UID")
		}
		p := policy(ns, name, privateSelector(ns, seen[k.to]))
		unmeshed(&p)
		rule := net.NetworkPolicyIngressRule{From: []net.NetworkPolicyPeer{{PodSelector: &meta.LabelSelector{MatchLabels: privateSelector(ns, seen[k.from])}}}}
		for _, l := range slices.CompactFunc(ports, func(a, b AppPort) bool { return a.Protocol == b.Protocol && a.Port == b.Port }) {
			rule.Ports = append(rule.Ports, port(l.Protocol, l.Port))
		}
		p.Spec.Ingress = []net.NetworkPolicyIngressRule{rule}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b net.NetworkPolicy) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

// WithdrawSource is the monotone update allowed during a partial refresh.
// It can remove one revoked namespace generation from previously owned grants,
// even when another tenant's inventory prevents a full compilation.
func WithdrawSource(p *net.NetworkPolicy, uid types.UID) *net.NetworkPolicy {
	if uid == "" || p == nil || p.Labels[ManagedBy] != Executor || p.Labels[ScopeLabel] == "" {
		return nil
	}
	revoked := func(peer net.NetworkPolicyPeer) bool {
		return peer.NamespaceSelector != nil && peer.NamespaceSelector.MatchLabels[ScopeLabel] == string(uid)
	}
	var next *net.NetworkPolicy
	for i, rule := range p.Spec.Ingress {
		if !slices.ContainsFunc(rule.From, revoked) {
			continue
		}
		if next == nil {
			next = p.DeepCopy()
		}
		next.Spec.Ingress[i].From = slices.DeleteFunc(next.Spec.Ingress[i].From, revoked)
	}
	if next != nil {
		// An empty From would allow all sources.
		next.Spec.Ingress = slices.DeleteFunc(next.Spec.Ingress, func(r net.NetworkPolicyIngressRule) bool { return len(r.From) == 0 })
	}
	return next
}
