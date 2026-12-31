package routecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func ownedTransport(p *net.NetworkPolicy, uid types.UID, pin string) bool {
	return pin != "" && uid != "" && p.Name == "mesh-inbound" && p.DeletionTimestamp == nil &&
		p.Labels[network.ManagedBy] == network.Executor && p.Labels[network.ScopeLabel] == string(uid) &&
		p.Annotations[installationKey] == pin && len(p.OwnerReferences) == 0 && len(p.Finalizers) == 0
}

func isolatedReceiver(ctx context.Context, c client.Reader, source *core.Service, uid, pin types.UID) error {
	var pods core.PodList
	if err := c.List(ctx, &pods, client.InNamespace(source.Namespace), client.MatchingLabels(source.Spec.Selector)); err != nil {
		return err
	}
	if pods.Continue != "" {
		return errPrivateRelease
	}
	selected := make([]labels.Set, 0, len(pods.Items))
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Labels[receiverLabel] != "true" || !access.ReadySharedProxy(p, privatePort) {
			return errPrivateRelease
		}
		selected = append(selected, p.Labels)
	}
	return isolatedSharedIngress(ctx, c, source.Namespace, uid, pin, selected)
}

// An additional ingress rule can bypass the gateway even when mesh-inbound is correct.
func isolatedSharedIngress(ctx context.Context, c client.Reader, namespace string, uid, pin types.UID, selected []labels.Set) error {
	var policies net.NetworkPolicyList
	if err := c.List(ctx, &policies, client.InNamespace(namespace)); err != nil {
		return err
	}
	if policies.Continue != "" || policies.RemainingItemCount != nil && *policies.RemainingItemCount != 0 || len(selected) == 0 {
		return errPrivateRelease
	}
	isolated := false
	for i := range policies.Items {
		rule := &policies.Items[i]
		if rule.DeletionTimestamp != nil {
			return errPrivateRelease
		}
		if rule.Name == "mesh-inbound" {
			if !ownedTransport(rule, uid, string(pin)) ||
				!reflect.DeepEqual(rule.Spec, network.GatewayTransport(map[string]string{constants.AppSharedEntrancesLabel: "true"})) {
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
		for _, pod := range selected {
			if selector.Matches(pod) {
				return errPrivateRelease
			}
		}
	}
	for _, pod := range selected {
		if !isolated || pod["linkerd.io/control-plane-ns"] != "os-mesh" || pod[constants.AppSharedEntrancesLabel] != "true" {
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
		if !declaredEntrance(cfg, &a, e) {
			pending = errors.Join(pending, errPrivateRelease)
			continue
		}
		var r srr.SharedRouteRegistry
		key := client.ObjectKey{Namespace: ns.Name, Name: gateway.ResourceNameForEntranceApp(strings.ToLower(a.Spec.Appid), e.Name)}
		if err = c.Get(ctx, key, &r); err == nil {
			err = pinPrivate(ctx, c, &ns, &a, cm, &r, e, base)
			if err == nil && entranceAuthLevel(e.AuthLevel) == constants.AuthorizationLevelOfPrivate {
				_, err = privatePlan(ctx, c, &r, pin, keys, true)
			}
		}
		pending = errors.Join(pending, err)
	}
	return pending
}

func needsPrivateReceiver(e app.Entrance) bool {
	return e.AuthLevel != "public" && e.AuthLevel != "internal"
}

func sharedBrowserService(svc *core.Service) bool {
	return svc.Spec.Type == core.ServiceTypeClusterIP && svc.Spec.ClusterIP != core.ClusterIPNone &&
		!svc.Spec.PublishNotReadyAddresses && len(svc.Spec.ExternalIPs) == 0 && len(svc.Spec.Selector) > 0
}

// Auth evaluates the current policy for each request. For ordinary apps an
// authLevel change does not change the listener. For shared apps the installed
// level also selects the receiver, independently of each viewer's settings.
func declaredEntrance(cfg *appcfg.ApplicationConfig, a *app.Application, e app.Entrance) bool {
	if strings.TrimSpace(e.Name) == "" || e.Host == "" || e.Port < 1 || e.Port > 65535 {
		return false
	}
	matches := func(entries []app.Entrance, matchLevel bool) bool {
		found := false
		for _, item := range entries {
			if !strings.EqualFold(strings.TrimSpace(item.Name), strings.TrimSpace(e.Name)) {
				if item.Host == e.Host && (item.Port == e.Port || cfg.IsShared() && (needsPrivateReceiver(item) || needsPrivateReceiver(e))) {
					return false
				}
				continue
			}
			if found || item.Name != e.Name || item.Host != e.Host || item.Port != e.Port {
				return false
			}
			level := entranceAuthLevel(item.AuthLevel)
			switch level {
			case constants.AuthorizationLevelOfPrivate, constants.AuthorizationLevelOfPublic, constants.AuthorizationLevelOfInternal:
			default:
				return false
			}
			if matchLevel && level != entranceAuthLevel(e.AuthLevel) {
				return false
			}
			found = true
		}
		return found
	}
	return matches(cfg.Entrances, cfg.IsShared()) && matches(a.Spec.Entrances, true)
}

func pinPrivate(ctx context.Context, c client.Client, ns *core.Namespace, a *app.Application, cm *core.ConfigMap, r *srr.SharedRouteRegistry, e app.Entrance, b EntryBinding) error {
	if r.UID == "" || r.Generation < 1 || r.DeletionTimestamp != nil || !meta.IsControlledBy(r, a) || len(r.OwnerReferences) != 1 ||
		r.Spec.RouteMode != srr.RouteModeGateway || r.Spec.EntranceClass != srr.EntranceClassApplication ||
		r.Spec.Upstream.ServiceName != e.Host || r.Spec.Upstream.Port != e.Port || r.Spec.Upstream.PortName != "" ||
		r.Spec.Upstream.ServiceNamespace != "" && r.Spec.Upstream.ServiceNamespace != ns.Name {
		return errPrivateRelease
	}
	index := "registry." + r.Name
	id := string(r.UID)
	if previous := cm.Data[index]; previous != "" && (previous != id || cm.Data[id] == "") {
		return errPrivateRelease
	}
	b.Registry, b.Generation, b.AuthLevel = r.Name, r.Generation, entranceAuthLevel(e.AuthLevel)
	var svc core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: e.Host}, &svc); err != nil {
		return err
	}
	if !releaseObject(&svc, a.Spec.Name) || len(svc.Spec.Selector) == 0 || !needsPrivateReceiver(e) && !sharedBrowserService(&svc) {
		return errPrivateRelease
	}
	b.ServiceUID = svc.UID
	if raw := cm.Data[id]; raw != "" {
		if cm.Data[index] != id {
			return errPrivateRelease
		}
		prior, err := decodePrivateBinding(raw)
		if err != nil || prior.Generation > b.Generation {
			return errPrivateRelease
		}
		b.AccountName, b.Backend.Account = prior.AccountName, prior.Backend.Account
		b.Backend.Controller, b.Backend.Listener = prior.Backend.Controller, prior.Backend.Listener
		prior.Generation = b.Generation
		if prior != b {
			return errPrivateRelease
		}
	} else {
		if err := bindSharedEndpoints(ctx, c, &svc, r, a, ns, &b); err != nil {
			return err
		}
		b.Backend.Account = types.UID(a.Annotations[access.AccountKey])
		if b.AccountName == "default" {
			var sa core.ServiceAccount
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: b.AccountName}, &sa); err != nil {
				return err
			}
			if sa.DeletionTimestamp != nil {
				return errPrivateRelease
			}
			b.Backend.Account = sa.UID
		}
	}
	if !b.matchesSharedIdentity(a) {
		return errPrivateRelease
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

// A direct entrance can target a secondary workload using the namespace default
// account. Its binding is local to this route and never grants a caller identity.
func (b EntryBinding) matchesSharedIdentity(a *app.Application) bool {
	primary := a.Annotations[access.WorkloadKey]
	if primary == "" || b.Backend.Controller == "" || b.Backend.Account == "" || b.AccountName == "" || b.Backend.Listener.Port <= 0 {
		return false
	}
	if b.AccountName == "default" {
		return (b.AuthLevel == "internal" || b.AuthLevel == "public") &&
			(primary != string(b.Backend.Controller) || a.Annotations[access.AccountNameKey] == "" && a.Annotations[access.AccountKey] == "")
	}
	return primary == string(b.Backend.Controller) && a.Annotations[access.AccountNameKey] == b.AccountName &&
		a.Annotations[access.AccountKey] == string(b.Backend.Account)
}

func bindSharedEndpoints(ctx context.Context, c client.Reader, svc *core.Service, r *srr.SharedRouteRegistry, a *app.Application, ns *core.Namespace, b *EntryBinding) error {
	var selected []labels.Set
	direct := b.AuthLevel == "public" || b.AuthLevel == "internal"
	receiver := func(ctr core.Container) bool { return ctr.Name == "olares-mesh-receiver" }
	ready, err := meshedEndpoints(ctx, c, svc, r.Spec.Upstream, func(p *core.Pod) error {
		var sel map[string]string
		uid, err := backendController(ctx, c, p, ns, a.Spec.Name, &sel)
		if err != nil || uid == "" {
			return errPrivateRelease
		}
		if b.Backend.Controller == "" {
			b.Backend.Controller, b.AccountName = uid, p.Spec.ServiceAccountName
		}
		if uid != b.Backend.Controller || p.Spec.ServiceAccountName != b.AccountName {
			return errPrivateRelease
		}
		if direct && (p.Labels[receiverLabel] != "" || slices.ContainsFunc(p.Spec.InitContainers, receiver) || slices.ContainsFunc(p.Spec.Containers, receiver)) {
			return errPrivateRelease
		}
		if b.AccountName == "default" {
			if !direct {
				return errPrivateRelease
			}
			selected = append(selected, p.Labels)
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
	if b.AccountName == "default" {
		return isolatedSharedIngress(ctx, c, ns.Name, ns.UID, types.UID(ns.Annotations[sharedInstall]), selected)
	}
	return nil
}
