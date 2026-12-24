package network

import (
	"context"
	"fmt"
	"net/netip"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

const wizardPolicy = "wizard-entry"
const wizardPin = access.WizardPin

func validLAN(cidr string) bool {
	p, err := netip.ParsePrefix(cidr)
	return err == nil && p.Masked().String() == cidr && p.Addr().Is4() && p.Addr().IsPrivate() && p.Bits() >= 16 && p.Bits() <= 30
}

func wizardSelector() map[string]string {
	return map[string]string{"app": "wizard", "linkerd.io/control-plane-ns": "os-mesh"}
}

func wizardIngress(ns, cidr string) *net.NetworkPolicy {
	return &net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: wizardPolicy, Namespace: ns}, Spec: net.NetworkPolicySpec{
		PodSelector: meta.LabelSelector{MatchLabels: wizardSelector()},
		PolicyTypes: []net.PolicyType{net.PolicyTypeIngress},
		Ingress: []net.NetworkPolicyIngressRule{{
			From:  []net.NetworkPolicyPeer{{IPBlock: &net.IPBlock{CIDR: cidr}}},
			Ports: []net.NetworkPolicyPort{{Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(intstr.FromInt32(80))}},
		}},
	}}
}

// Use only the enrolled node's connected private network, never an inferred
// public address or a Pod network. Local NodePort preserves the source address.
func wizardLAN(node string, nodes []core.Node, pin string) (string, string) {
	var lan, tunnel string
	for _, n := range nodes {
		if n.Name != node || n.UID == "" || n.DeletionTimestamp != nil {
			continue
		}
		p, err := netip.ParsePrefix(n.Annotations["projectcalico.org/IPv4Address"])
		if err != nil || string(n.UID)+"@"+p.String() != pin || !validLAN(p.Masked().String()) {
			return "", ""
		}
		if !slices.ContainsFunc(n.Status.Addresses, func(a core.NodeAddress) bool { return a.Type == core.NodeInternalIP && a.Address == p.Addr().String() }) {
			return "", ""
		}
		lan = p.Masked().String()
		tunnel = n.Annotations["projectcalico.org/IPv4IPIPTunnelAddr"]
	}
	if lan == "" {
		return "", ""
	}
	p, _ := netip.ParsePrefix(lan)
	for _, n := range nodes {
		for _, raw := range append(slices.Clone(n.Spec.PodCIDRs), n.Spec.PodCIDR) {
			if raw == "" {
				continue
			}
			q, err := netip.ParsePrefix(raw)
			if err != nil || q.Overlaps(p) {
				return "", ""
			}
		}
		if ip, err := netip.ParseAddr(n.Annotations["projectcalico.org/IPv4IPIPTunnelAddr"]); err == nil && p.Contains(ip) {
			return "", ""
		}
	}
	return lan, tunnel
}

func wizardService(s *core.Service) bool {
	return access.WizardService(s) && s.Spec.Type == core.ServiceTypeNodePort
}

// Enrollment is written by the installer after the first tenant handoff.
// Re-resolve every UID. A service name, Helm label or a reused address alone
// must never allow a new deployment to inherit the activation grant.
func (e *executor) wizardEntry(ctx context.Context, ns *core.Namespace, nodes []core.Node, list *net.NetworkPolicyList) (*net.NetworkPolicy, error) {
	svc, err := e.kube.CoreV1().Services(ns.Name).Get(ctx, "wizard", meta.GetOptions{})
	if access.MissingObject(err, "", "services", "wizard") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if svc.Annotations[wizardPin] == "" {
		return nil, nil
	}
	if err := e.checkGuard(ctx, wizardGuard); err != nil {
		return nil, err
	}
	registry := access.Registry{Client: e.kube, Dynamic: e.mesh}
	binding, completed, err := registry.Wizard(ctx, ns, svc, e.Installation)
	if err != nil {
		return nil, err
	}
	if completed {
		return nil, e.retireWizard(ctx, registry, ns, svc, binding, list)
	}
	if !wizardService(svc) {
		return nil, nil
	}
	owner, uid := binding.Owner, binding.Deployment
	d, err := e.kube.AppsV1().Deployments(ns.Name).Get(ctx, "wizard", meta.GetOptions{})
	if access.MissingObject(err, "apps", "deployments", "wizard") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !binding.OwnsDeployment(d) {
		return nil, nil
	}
	r := access.Receiver{
		Instance: access.Instance{
			Namespace: ns.Name, NamespaceType: "UserSpace", Owner: owner, NamespaceUID: ns.UID,
			Application: "wizard", Account: "bfl-wizard", AccountUID: binding.Account,
			InstallationUID: uid, WorkloadUID: uid,
		},
		Service: "wizard", ServiceUID: svc.UID, Port: 80, PortName: svc.Spec.Ports[0].Name,
		TargetPort: 80, Selector: svc.Spec.Selector,
	}
	live, ok, err := r.Observe(ctx, e.kube, nil)
	if err != nil {
		return nil, err
	}
	if !ok || !access.WizardRelease(&live.Account, ns.Name) || live.Service.ResourceVersion != svc.ResourceVersion || !r.WizardReady(live) {
		return nil, nil
	}
	lan, tunnel := wizardLAN(live.Pods[0].Spec.NodeName, nodes, binding.Node)
	if lan == "" {
		return nil, fmt.Errorf("wizard entry requires the enrolled local management network")
	}
	addr, err := netip.ParseAddr(svc.Spec.ClusterIP)
	network, _ := netip.ParsePrefix(lan)
	if err != nil || network.Contains(addr) {
		return nil, fmt.Errorf("wizard network overlaps service address")
	}
	objects := wizardObjects(ns.Name, owner, uid, lan, tunnel)
	open := slices.ContainsFunc(list.Items, func(p net.NetworkPolicy) bool { return p.Name == wizardPolicy })
	ready, err := e.ensureWizard(ctx, objects, open)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, fmt.Errorf("awaiting Wizard route acceptance")
	}
	p := wizardIngress(ns.Name, lan)
	p.Annotations = map[string]string{access.WorkloadKey: string(uid)}
	return p, nil
}
