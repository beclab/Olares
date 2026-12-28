package routecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	strict "sigs.k8s.io/json"
)

// The existing security controller may add one Calico tunnel rule.
// Validate every host against live nodes, including the /32 prefix.
func validSharedIngress(ctx context.Context, c client.Reader, rules []net.NetworkPolicyIngressRule) bool {
	if len(rules) < 1 || len(rules) > 2 || !reflect.DeepEqual(rules[0], security.NPSharedEntrance.Spec.Ingress[0]) {
		return false
	}
	if len(rules) == 1 {
		return true
	}
	if len(rules[1].From) == 0 || len(rules[1].Ports) != 0 {
		return false
	}
	var nodes core.NodeList
	if c.List(ctx, &nodes) != nil || nodes.Continue != "" {
		return false
	}
	allowed := map[string]bool{}
	for _, node := range nodes.Items {
		ip, err := netip.ParseAddr(node.Annotations[utils.CalicoTunnelAddrAnnotation])
		if err == nil && ip.Is4() && ip.IsPrivate() && node.UID != "" && node.DeletionTimestamp == nil {
			allowed[ip.String()+"/32"] = true
		}
	}
	for _, p := range rules[1].From {
		if p.NamespaceSelector != nil || p.PodSelector != nil || p.IPBlock == nil || len(p.IPBlock.Except) != 0 || !allowed[p.IPBlock.CIDR] {
			return false
		}
	}
	return true
}

// Reject additive ingress rules that could reopen a direct path to the
// unverified backend. Shared namespaces keep their existing policy writer.
func isolatedReceiver(ctx context.Context, c client.Reader, source *core.Service) error {
	var policies net.NetworkPolicyList
	var pods core.PodList
	scope := client.InNamespace(source.Namespace)
	if err := c.List(ctx, &policies, scope); err != nil {
		return err
	}
	if err := c.List(ctx, &pods, scope, client.MatchingLabels(source.Spec.Selector)); err != nil {
		return err
	}
	if policies.Continue != "" || pods.Continue != "" || len(pods.Items) == 0 {
		return errPrivateRelease
	}
	isolated := false
	for i := range policies.Items {
		rule := &policies.Items[i]
		if rule.DeletionTimestamp != nil {
			return errPrivateRelease
		}
		if rule.Name == security.SharedEntranceNetworkPolicyName {
			if !reflect.DeepEqual(rule.Spec.PodSelector, security.NPSharedEntrance.Spec.PodSelector) ||
				!slices.Contains(rule.Spec.PolicyTypes, net.PolicyTypeIngress) || !validSharedIngress(ctx, c, rule.Spec.Ingress) {
				return errPrivateRelease
			}
			isolated = true
			continue
		}
		if len(rule.Spec.Ingress) == 0 {
			continue
		}
		selector, err := meta.LabelSelectorAsSelector(&rule.Spec.PodSelector)
		if err != nil {
			return err
		}
		for _, pod := range pods.Items {
			if selector.Matches(labels.Set(pod.Labels)) {
				return errPrivateRelease
			}
		}
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if !isolated || p.Labels[constants.AppSharedEntrancesLabel] != "true" || p.Labels[receiverLabel] != "true" ||
			!access.ReadySharedProxy(p, privatePort) {
			return errPrivateRelease
		}
	}
	return nil
}

func approvedPrivate(cm *core.ConfigMap, b EntryBinding) bool {
	p := cm.Annotations
	return b.Backend.Manager != "" && b.OwnerUID != "" && b.GrantUID != "" && b.AuthUID != "" &&
		p[managerPin] == string(b.Backend.Manager) && p[ownerPin] == string(b.OwnerUID) && p[grantPin] == string(b.GrantUID) &&
		p[authPin] == string(b.AuthUID)
}

// StagePrivate is triggered only by an installer receipt in the control
// namespace. It never grants itself access to a workload namespace.
func StagePrivate(ctx context.Context, c client.Client, cm *core.ConfigMap, pin types.UID) error {
	name, found := strings.CutPrefix(cm.Name, PrivatePrefix)
	if !found || !applicationNamespace(name) || pin == "" || cm.Namespace != entryControl || cm.UID == "" ||
		cm.DeletionTimestamp != nil || cm.Annotations[sharedInstall] != string(pin) {
		return errPrivateRelease
	}
	var ns core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
		return err
	}
	if ns.UID == "" || cm.Annotations[namespacePin] != string(ns.UID) || ns.Annotations[sharedInstall] != string(pin) ||
		ns.Labels[entryNamespaceLabel] != "true" || !appcfg.IsShared(&ns) {
		return errPrivateRelease
	}
	m, cfg, err := privateManager(ctx, c, &ns)
	if err != nil || ns.Annotations[managerPin] != string(m.UID) || cm.Annotations[managerPin] != string(m.UID) {
		return errPrivateRelease
	}
	var a app.Application
	if err = c.Get(ctx, client.ObjectKey{Name: m.Name}, &a); err != nil {
		return err
	}
	if a.UID == "" || a.DeletionTimestamp != nil || a.Spec.Namespace != name || a.Spec.Name != m.Spec.AppName ||
		a.Spec.Owner != m.Spec.AppOwner || !appcfg.IsShared(&a) || a.Spec.IsSysApp {
		return errPrivateRelease
	}
	base, err := entryOwner(ctx, c, a.Spec.Owner)
	if err != nil || base.CreatorUID != "" || base.Zone == "" {
		return errPrivateRelease
	}
	base.Backend.Manager, base.Backend.Application = m.UID, a.UID
	base.NamespaceUID, base.GrantUID = ns.UID, types.UID(cm.Annotations[grantPin])
	if err = verifyEntryGrant(ctx, c, name, base.GrantUID); err != nil {
		return err
	}
	base.AuthUID, err = readyReceiver(ctx, c, authNamespace, authBackend, 9091)
	if err != nil || !approvedPrivate(cm, base) {
		return errPrivateRelease
	}
	keys := types.UID(cm.Annotations[keysPin])
	if keys == "" {
		return errPrivateRelease
	}
	var pending error
	for _, e := range a.Spec.Entrances {
		if !declaredEntrance(cfg, e) {
			pending = errors.Join(pending, errPrivateRelease)
			continue
		}
		var r srr.SharedRouteRegistry
		key := client.ObjectKey{Namespace: ns.Name, Name: gateway.ResourceNameForEntranceApp(strings.ToLower(a.Spec.Appid), e.Name)}
		if err = c.Get(ctx, key, &r); err == nil {
			err = pinPrivate(ctx, c, &ns, &a, cm, &r, e, base)
			if err == nil && (e.AuthLevel == "" || e.AuthLevel == "private") {
				_, err = privatePlan(ctx, c, &r, pin, keys, true)
			}
		}
		pending = errors.Join(pending, err)
	}
	return pending
}

func declaredEntrance(cfg *appcfg.ApplicationConfig, e app.Entrance) bool {
	switch e.AuthLevel {
	case "private", "", "public", "internal":
	default:
		return false
	}
	found := false
	for _, item := range cfg.Entrances {
		if item.Name != e.Name && item.Host != e.Host {
			continue
		}
		if found || item.Name != e.Name || item.Host != e.Host || item.Port != e.Port || item.AuthLevel != e.AuthLevel {
			return false
		}
		found = true
	}
	return found
}

func pinPrivate(ctx context.Context, c client.Client, ns *core.Namespace, a *app.Application, cm *core.ConfigMap, r *srr.SharedRouteRegistry, e app.Entrance, b EntryBinding) error {
	if r.UID == "" || r.Generation < 1 || r.DeletionTimestamp != nil || !meta.IsControlledBy(r, a) || len(r.OwnerReferences) != 1 ||
		r.Spec.RouteMode != srr.RouteModeGateway || r.Spec.EntranceClass != srr.EntranceClassApplication ||
		r.Spec.Upstream.ServiceName != e.Host || r.Spec.Upstream.Port != e.Port ||
		r.Spec.Upstream.ServiceNamespace != "" && r.Spec.Upstream.ServiceNamespace != ns.Name {
		return errPrivateRelease
	}
	index := "registry." + r.Name
	id := string(r.UID)
	if previous := cm.Data[index]; previous != "" && (previous != id || cm.Data[id] == "") {
		return errPrivateRelease
	}
	b.Registry, b.Generation, b.AuthLevel = r.Name, r.Generation, e.AuthLevel
	b.AccountName = a.Annotations[access.AccountNameKey]
	b.Backend.Account = types.UID(a.Annotations[access.AccountKey])
	b.Backend.Controller = types.UID(a.Annotations[access.WorkloadKey])
	var svc core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: e.Host}, &svc); err != nil {
		return err
	}
	if !releaseObject(&svc, a.Spec.Name) || len(svc.Spec.Selector) == 0 || b.AccountName == "" || b.AccountName == "default" ||
		b.Backend.Account == "" || b.Backend.Controller == "" {
		return errPrivateRelease
	}
	b.ServiceUID = svc.UID
	var prior EntryBinding
	if raw := cm.Data[id]; raw != "" {
		if cm.Data[index] != id {
			return errPrivateRelease
		}
		if issues, err := strict.UnmarshalStrict([]byte(raw), &prior); err != nil || len(issues) != 0 || prior.Generation > b.Generation {
			return errPrivateRelease
		}
		b.Backend.Listener = prior.Backend.Listener
		prior.Generation = b.Generation
		if prior != b {
			return errPrivateRelease
		}
	} else {
		if err := bindSharedEndpoints(ctx, c, &svc, r, a, ns, &b); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if cm.Data[index] == id && cm.Data[id] == string(raw) {
		return nil
	}
	next := cm.DeepCopy()
	if next.Data == nil {
		next.Data = map[string]string{}
	}
	next.Data[index], next.Data[id] = id, string(raw)
	if err := c.Update(ctx, next); err != nil {
		return err
	}
	*cm = *next
	return nil
}

func bindSharedEndpoints(ctx context.Context, c client.Reader, svc *core.Service, r *srr.SharedRouteRegistry, a *app.Application, ns *core.Namespace, b *EntryBinding) error {
	ready, err := meshedEndpoints(ctx, c, svc, r.Spec.Upstream, func(p *core.Pod) error {
		var sel map[string]string
		uid, err := backendController(ctx, c, p, ns, a.Spec.Name, &sel)
		if err != nil || uid != b.Backend.Controller || p.Spec.ServiceAccountName != b.AccountName {
			return errPrivateRelease
		}
		direct := b.AuthLevel == "public" || b.AuthLevel == "internal"
		receiver := func(ctr core.Container) bool { return ctr.Name == "olares-mesh-receiver" }
		if direct && (p.Labels[receiverLabel] != "" || slices.ContainsFunc(p.Spec.InitContainers, receiver)) {
			return errPrivateRelease
		}
		return nil
	}, func(_ *core.Pod, port int32) error {
		if b.Backend.Listener.Port != 0 && b.Backend.Listener.Port != port {
			return errPrivateRelease
		}
		b.Backend.Listener.Port = port
		return nil
	})
	if err != nil || !ready {
		return errPrivateRelease
	}
	return nil
}
