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
	strict "sigs.k8s.io/json"
)

func ownedTransport(p *net.NetworkPolicy, uid types.UID, pin string) bool {
	return pin != "" && uid != "" && p.Name == "mesh-inbound" && p.DeletionTimestamp == nil &&
		p.Labels[network.ManagedBy] == network.Executor && p.Labels[network.ScopeLabel] == string(uid) &&
		p.Annotations[installationKey] == pin && len(p.OwnerReferences) == 0 && len(p.Finalizers) == 0
}

// Reject additive ingress rules that could reopen a direct path to the
// unverified backend, including after a network policy migration.
func isolatedReceiver(ctx context.Context, c client.Reader, source *core.Service, uid, pin types.UID) error {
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
		for _, pod := range pods.Items {
			if selector.Matches(labels.Set(pod.Labels)) {
				return errPrivateRelease
			}
		}
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if !isolated || p.Labels["linkerd.io/control-plane-ns"] != "os-mesh" || p.Labels[constants.AppSharedEntrancesLabel] != "true" || p.Labels[receiverLabel] != "true" ||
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
		if !declaredEntrance(cfg, &a, e) {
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

func needsPrivateReceiver(e app.Entrance) bool {
	return e.AuthLevel != "public" && e.AuthLevel != "internal"
}

// Match the registry name and the exact declared listener. A Service may
// expose multiple ports, but a private Shared receiver binds only one backend.
func declaredEntrance(cfg *appcfg.ApplicationConfig, a *app.Application, e app.Entrance) bool {
	if strings.TrimSpace(e.Name) == "" || e.Host == "" || e.Port < 1 || e.Port > 65535 {
		return false
	}
	switch e.AuthLevel {
	case "private", "", "public", "internal":
	default:
		return false
	}
	for _, entries := range [][]app.Entrance{cfg.Entrances, a.Spec.Entrances} {
		found := false
		for _, item := range entries {
			if !strings.EqualFold(strings.TrimSpace(item.Name), strings.TrimSpace(e.Name)) {
				if item.Host == e.Host && (item.Port == e.Port || cfg.IsShared() && (needsPrivateReceiver(item) || needsPrivateReceiver(e))) {
					return false
				}
				continue
			}
			if found || item.Name != e.Name || item.Host != e.Host || item.Port != e.Port || item.AuthLevel != e.AuthLevel {
				return false
			}
			found = true
		}
		if !found {
			return false
		}
	}
	return true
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
