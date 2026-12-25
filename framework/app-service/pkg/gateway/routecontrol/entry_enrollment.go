package routecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	gateway "github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	application "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Fixed platform receivers are independent of Helm application enrollment.
type entryReceiver struct {
	deployment, account, app string
	target                   int32
}

var entryReceivers = map[string]entryReceiver{
	"settings-secrets":    {"infisical-deployment", "infisical-sa", "infisical", 8080},
	"settings-vault":      {"vault-server", "bfl-vault", "vault-server", 3010},
	marketBackend:         {"market-deployment", "market-sa", "appstore", 8080},
	"market-open":         {"olares-app-deployment", "system-frontend", "olares-app", 3011},
	"dashboard-service":   {"olares-app-deployment", "system-frontend", "olares-app", 81},
	"control-hub-service": {"olares-app-deployment", "system-frontend", "olares-app", 82},
	"headscale-svc":       {"olares-app-deployment", "system-frontend", "olares-app", 85},
	"settings-service":    {"olares-app-deployment", "system-frontend", "olares-app", 86},
	"files-fe-service":    {"olares-app-deployment", "system-frontend", "olares-app", 88},
	"vault-service":       {"olares-app-deployment", "system-frontend", "olares-app", 89},
	"appstore-fe-service": {"olares-app-deployment", "system-frontend", "olares-app", 90},
	"share-fe-service":    {"olares-app-deployment", "system-frontend", "olares-app", 92},

	"wizard":          {"wizard", "bfl-wizard", "wizard", 80},
	"authelia-svc":    {"authelia-deployment", "bfl-login", "authelia", 80},
	"edge-desktop":    {"olares-app-deployment", "system-frontend", "olares-app", 91},
	"profile-service": {"olares-app-deployment", "system-frontend", "olares-app", 8090},
	authBackend:       {authBackend, authBackend, authBackend, 9091},
}

func receiverUID(ctx context.Context, c client.Reader, ns, service string, port int32) (types.UID, error) {
	want, ok := entryReceivers[service]
	if !ok {
		return "", fmt.Errorf("unknown Entry receiver")
	}
	var svc core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: service}, &svc); err != nil {
		return "", err
	}
	var d apps.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: want.deployment}, &d); err != nil {
		return "", err
	}
	if service == "profile-service" && port == 80 {
		want.target = 83
	}
	if want.account == "system-frontend" && (d.Labels["applications.app.bytetrade.io/name"] != "olares-app" || d.Labels["applications.app.bytetrade.io/owner"] == "" || "user-space-"+d.Labels["applications.app.bytetrade.io/owner"] != ns) {
		return "", fmt.Errorf("invalid system frontend owner")
	}
	tpl := d.Spec.Template
	selector := map[string]string{"app": want.app}
	settings := service == "settings-secrets" || service == "settings-vault"
	if settings && (svc.Spec.Type != core.ServiceTypeClusterIP || svc.Spec.PublishNotReadyAddresses || len(svc.Spec.Ports) != 1) {
		return "", fmt.Errorf("invalid Settings listener")
	}
	if service == marketBackend || settings {
		selector["linkerd.io/control-plane-ns"] = "os-mesh"
	}
	if d.UID == "" || d.DeletionTimestamp != nil || tpl.Spec.ServiceAccountName != want.account || tpl.Annotations["linkerd.io/inject"] != "enabled" || tpl.Labels["app"] != want.app ||
		svc.UID == "" || svc.DeletionTimestamp != nil || svc.Spec.Type == core.ServiceTypeExternalName || !maps.Equal(svc.Spec.Selector, selector) ||
		!slices.ContainsFunc(svc.Spec.Ports, func(p core.ServicePort) bool {
			return p.Port == port && p.Protocol == core.ProtocolTCP && p.TargetPort == intstr.FromInt32(want.target)
		}) {
		return "", fmt.Errorf("unexpected Entry receiver %s/%s", ns, service)
	}
	return svc.UID, nil
}

const entryOwnerKey = access.Group + "/entry-owner"

func boundReceiverGrant(ctx context.Context, c client.Client, ns *core.Namespace, owner EntryBinding, pin types.UID, namespace, name string, spec map[string]any) (*unstructured.Unstructured, error) {
	grant := new(unstructured.Unstructured)
	grant.SetGroupVersionKind(referenceGrantGVK)
	key := client.ObjectKey{Namespace: namespace, Name: name}
	err := c.Get(ctx, key, grant)
	if apierrors.IsNotFound(err) {
		grant.SetNamespace(key.Namespace)
		grant.SetName(key.Name)
		if strings.HasPrefix(name, backendGrantPrefix) {
			grant.SetLabels(map[string]string{access.Group + "/entry-backend": "true"})
		}
		grant.SetOwnerReferences([]meta.OwnerReference{{APIVersion: "v1", Kind: "Namespace", Name: ns.Name, UID: ns.UID}})
		grant.SetAnnotations(map[string]string{access.InstallationKey: string(pin), entryOwnerKey: string(owner.OwnerUID)})
		grant.Object["spec"] = spec
		if err = c.Create(ctx, grant); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return checkReceiverGrant(grant, ns, owner, pin, spec)
}

func checkReceiverGrant(grant *unstructured.Unstructured, ns *core.Namespace, owner EntryBinding, pin types.UID, spec map[string]any) (*unstructured.Unstructured, error) {
	refs := grant.GetOwnerReferences()
	a := grant.GetAnnotations()
	if grant.GetUID() == "" || grant.GetDeletionTimestamp() != nil || len(refs) != 1 || refs[0].Kind != "Namespace" || refs[0].APIVersion != "v1" || refs[0].Name != ns.Name || refs[0].UID != ns.UID || a[access.InstallationKey] != string(pin) || a[entryOwnerKey] != string(owner.OwnerUID) || !reflect.DeepEqual(grant.Object["spec"], spec) {
		return nil, fmt.Errorf("foreign Entry verification grant")
	}
	return grant, nil
}

func marketGrantSpec(ns string) map[string]any {
	return entryServiceGrant(ns, marketBackend)
}

func entryServiceGrant(ns, service string) map[string]any {
	return map[string]any{
		"from": []any{map[string]any{"group": gatewayGVK.Group, "kind": "HTTPRoute", "namespace": ns}},
		"to":   []any{map[string]any{"group": "", "kind": "Service", "name": service}},
	}
}

// Do not transfer the grant to a same-name replacement tenant. Kubernetes
// collects the cross-namespace grant with its cluster-scoped Namespace owner.
func enrollGrant(ctx context.Context, base client.Client, ns *core.Namespace, owner EntryBinding, pin, auth types.UID, previous access.EntryRoutes) (access.EntryRoutes, error) {
	c := observeEntry(base)
	grant, err := boundReceiverGrant(ctx, c, ns, owner, pin, authNamespace, "entry-auth-"+ns.Name, entryGrantSpec(ns.Name))
	if err != nil {
		return nil, err
	}
	bindings := map[types.UID]EntryBinding{}
	ids := access.EntryRoutes{}
	var routes srr.SharedRouteRegistryList
	if err = c.List(ctx, &routes, client.InNamespace(ns.Name)); err != nil {
		return nil, err
	}
	if routes.Continue != "" {
		return nil, fmt.Errorf("incomplete system routes")
	}
	for i := range routes.Items {
		r := &routes.Items[i]
		if _, fixed := systems[r.Name]; !fixed || r.UID == "" {
			continue
		}
		// Preserve only an already enrolled UID during withdrawal. A matching
		// name or a copied label cannot enroll a new writer.
		if previous[r.Name] == r.UID {
			ids[r.Name] = r.UID
		}
		b := owner
		uid, err := routeReceiver(ctx, c, r, ns, &b)
		if err != nil {
			if !apierrors.IsNotFound(err) {
				klog.ErrorS(err, "Entry receiver not enrolled", "namespace", ns.Name, "route", r.Name)
			}
			continue
		}
		if r.Name == "sys-settings" {
			if err := b.enrollSettings(ctx, c, ns, pin); err != nil {
				klog.ErrorS(err, "Settings entry pending", "namespace", ns.Name)
				continue
			}
		}
		if r.Name == "sys-market" {
			b.MarketUID, err = receiverUID(ctx, c, authNamespace, marketBackend, 81)
			if err != nil {
				continue
			}
			b.LaunchUID, err = receiverUID(ctx, c, ns.Name, "market-open", 3010)
			if err != nil {
				continue
			}
			g, err := boundReceiverGrant(ctx, c, ns, owner, pin, authNamespace, "entry-market-"+ns.Name, marketGrantSpec(ns.Name))
			if err != nil {
				return nil, err
			}
			b.MarketGrantUID = g.GetUID()
		}
		b.NamespaceUID, b.ServiceUID, b.AuthUID, b.GrantUID, b.Generation = ns.UID, uid, auth, grant.GetUID(), r.Generation
		if _, err = b.compileWithGrants(r, func(name string) (access.SystemRelease, error) { return access.ReadGatewayRelease(ctx, c, pin, name) }); err != nil {
			continue
		}
		ids[r.Name] = r.UID
		bindings[r.UID] = b
	}
	if c.err != nil {
		return nil, c.err
	}
	return ids, writeBindings(ctx, c, grant, bindings)
}

func entryTenant(ctx context.Context, c client.Client, ns *core.Namespace, scope string, pin, auth types.UID, previous access.EntryRoutes, listeners map[types.UID]network.Entrance) (access.EntryRoutes, error) {
	name := ns.Name
	uid, _, _ := strings.Cut(scope, "/")
	tenant := ns.Labels["bytetrade.io/ns-owner"]
	userSpace := strings.HasPrefix(name, "user-space-")
	if uid == "" || uid != string(ns.UID) || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || tenant == "" || userSpace && (ns.Labels["bytetrade.io/ns-type"] != "user-space" || name != "user-space-"+tenant) || !userSpace && (strings.HasPrefix(name, "os-") || strings.HasPrefix(name, "user-system-")) {
		return nil, fmt.Errorf("invalid Entry tenant namespace")
	}
	b, err := entryOwner(ctx, c, tenant)
	if err != nil || b.Zone == "" {
		return previous, err
	}
	if !userSpace {
		return enrollApplications(ctx, c, ns, b, pin, auth, previous, listeners)
	}
	if ns.Labels[entryNamespaceLabel] != "true" {
		ns.Labels[entryNamespaceLabel] = "true"
		if err = c.Update(ctx, ns); err != nil {
			return nil, err
		}
	}
	return enrollGrant(ctx, c, ns, b, pin, auth, previous)
}

// SyncSystemEntries runs in admission, never in the route writer. The caller
// persists the resulting scope and its guard together with the normal handoff.
func SyncSystemEntries(ctx context.Context, c client.Client, control *core.Namespace, names map[string]string) error {
	return SyncEntryNamespace(ctx, c, control, names, "")
}

// ErrEntryPending indicates a complete snapshot with one or more pending
// routes. Commit the valid changes (including withdrawals) before retrying.
var ErrEntryPending = errors.New("waiting for application entry dependencies")

// SyncEntryNamespace reconciles one source and all its entrance classes together.
// An empty source requests the periodic full inventory. Events are hints only.
func SyncEntryNamespace(ctx context.Context, c client.Client, control *core.Namespace, names map[string]string, source string) error {
	if source != "" && !access.ApplicationNamespace(source) {
		return fmt.Errorf("invalid application entry scope")
	}
	if control.UID == "" || control.Name != access.Namespace || control.DeletionTimestamp != nil {
		return fmt.Errorf("invalid Entry installation")
	}
	if err := entryGatewayReady(ctx, c, true); err != nil {
		return err
	}
	auth, err := receiverUID(ctx, c, authNamespace, authBackend, 9091)
	if err != nil {
		return err
	}
	var sa core.ServiceAccount
	if err = c.Get(ctx, client.ObjectKey{Namespace: authNamespace, Name: access.AppServiceAccount}, &sa); err != nil {
		return err
	}
	if sa.UID == "" || sa.DeletionTimestamp != nil {
		return fmt.Errorf("invalid Entry writer")
	}
	var hosts []string
	var prior map[types.UID]network.Entrance
	if source == "" {
		hosts, err = entryHosts(ctx, c, control.UID)
		if err != nil {
			return err
		}
	} else {
		if control.Annotations[access.Group+"/entry-writer"] != string(sa.UID) {
			return fmt.Errorf("waiting for Entry writer handoff")
		}
		if err := json.Unmarshal([]byte(control.Annotations[network.EntrancesKey]), &prior); err != nil || prior == nil {
			return fmt.Errorf("invalid prior Entry listeners")
		}
	}
	routes := map[string]access.EntryRoutes{}
	if raw := control.Annotations[access.Group+"/entry-routes"]; raw != "" {
		if err = json.Unmarshal([]byte(raw), &routes); err != nil || routes == nil {
			return fmt.Errorf("invalid prior Entry registrations")
		}
	}
	// Discover receiving namespaces from existing route intents too. Do not
	// manufacture caller identities or change managedSpaces' SA requirements.
	var candidates map[string]string
	opts := []client.ListOption{client.MatchingLabels{ManagedByLabel: ManagedByValue}}
	if source == "" {
		candidates = maps.Clone(names)
		for name := range routes {
			if _, ok := names[name]; !ok {
				delete(routes, name)
			}
		}
	} else {
		opts = append(opts, client.InNamespace(source))
		candidates = map[string]string{}
		if v, ok := names[source]; ok {
			candidates[source] = v
		}
	}
	var intents srr.SharedRouteRegistryList
	if err := c.List(ctx, &intents, opts...); err != nil {
		return err
	}
	if intents.Continue != "" {
		return fmt.Errorf("incomplete Entry intents")
	}
	for j := range intents.Items {
		r := &intents.Items[j]
		if source != "" && r.Namespace != source {
			return fmt.Errorf("out-of-scope Entry intent")
		}
		if _, ok := candidates[r.Namespace]; !ok && !strings.HasPrefix(r.Namespace, "user-") && r.DeletionTimestamp == nil && r.Spec.RouteMode == srr.RouteModeGateway {
			candidates[r.Namespace] = ""
		}
	}
	listeners := map[types.UID]network.Entrance{}
	var receivers PendingReceivers
	previous := routes[source]
	pending := map[string]bool{}
	for name, v := range candidates {
		if strings.HasPrefix(name, "os-") || strings.HasPrefix(name, "user-system-") {
			continue
		}

		var ns core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
			if source != "" {
				return client.IgnoreNotFound(err)
			}
			if !apierrors.IsNotFound(err) {
				pending[name] = true
			}
			klog.ErrorS(err, "Entry namespace pending", "namespace", name)
			continue
		}
		if ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive {
			// Preserve owner pins for DELETE without publishing the listener.
			continue
		}
		if v == "" {
			v = string(ns.UID) + "/false"
		}
		obs := observeEntry(c)
		ids, err := entryTenant(ctx, obs, &ns, v, control.UID, auth, routes[name], listeners)
		if retry := obs.retry(err); retry != nil {
			if source != "" {
				return retry
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			pending[name] = true
			klog.ErrorS(retry, "Entry observation incomplete", "namespace", name)
			continue
		}
		if source != "" {
			if err != nil {
				return err
			}
			receivers = obs.receivers
		}
		if err != nil {
			// A pending tenant may not delay admission for its peers.
			klog.ErrorS(err, "Gateway entry pending", "namespace", name)
			continue
		}
		if len(ids) > 0 {
			id, _, _ := strings.Cut(v, "/")
			names[name] = id + "/true"
			routes[name] = ids
		} else {
			delete(routes, name)
		}
	}
	for _, l := range listeners {
		if source != "" {
			id, _, _ := strings.Cut(names[l.Namespace], "/")
			if id != "" && id != string(l.NamespaceUID) {
				return fmt.Errorf("replaced Entry listener namespace")
			}
		}
		names[l.Namespace] = string(l.NamespaceUID) + "/true"
	}
	// Cross-namespace shared listeners belong to the source registry UID,
	// not the backend namespace. Never drop another source's listeners.
	if source != "" {
		for _, id := range previous {
			delete(prior, id)
		}
		maps.Copy(prior, listeners)
		listeners = prior
	}
	// Retain only previously admitted listeners for an unreadable tenant.
	// Never expand the scope or transfer a listener to a replacement UID.
	if raw := control.Annotations[network.EntrancesKey]; len(pending) > 0 && raw != "" {
		var prior map[types.UID]network.Entrance
		if err := json.Unmarshal([]byte(raw), &prior); err != nil {
			return err
		}
		for j := range intents.Items {
			r := &intents.Items[j]
			if !pending[r.Namespace] || r.DeletionTimestamp != nil || r.UID == "" || routes[r.Namespace][r.Name] != r.UID {
				continue
			}
			if l, ok := prior[r.UID]; ok && l.NamespaceUID != "" && names[l.Namespace] == string(l.NamespaceUID)+"/true" {
				listeners[r.UID] = l
			}
		}
	}
	published, err := json.Marshal(listeners)
	if err != nil {
		return err
	}
	data, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	if control.Annotations == nil {
		control.Annotations = map[string]string{}
	}
	control.Annotations[network.EntrancesKey] = string(published)
	control.Annotations[access.Group+"/entry-routes"] = string(data)
	control.Annotations[access.Group+"/entry-writer"] = string(sa.UID)
	if source == "" {
		control.Annotations[access.Group+"/entry-hosts"] = strings.Join(hosts, ",")
	} else if len(receivers) > 0 {
		return receivers
	} else {
		for i := range intents.Items {
			r := &intents.Items[i]
			if r.DeletionTimestamp == nil && r.Spec.RouteMode == srr.RouteModeGateway && listeners[r.UID].Namespace == "" {
				return ErrEntryPending
			}
		}
	}
	return nil
}

// Bind application entrances to the installed workload, independently of
// the SRR writer. Replacing the account or backing controller revokes it.
func routeReceiver(ctx context.Context, c client.Reader, r *srr.SharedRouteRegistry, ns *core.Namespace, b *EntryBinding) (types.UID, error) {
	if target, fixed := systems[r.Name]; fixed {
		if r.Labels[ManagedByLabel] != ManagedByValue || r.Labels["gateway.olares.io/system-plane"] != "true" {
			return "", fmt.Errorf("foreign system entry")
		}
		return receiverUID(ctx, c, r.Namespace, target.service, target.port)
	}
	owner := meta.GetControllerOf(r)
	if b.CreatorUID != "" || owner == nil || len(r.OwnerReferences) != 1 || owner.Kind != "Application" || owner.APIVersion != application.GroupVersion.String() || owner.UID == "" ||
		r.Labels[ManagedByLabel] != ManagedByValue || r.Labels["gateway.olares.io/system-plane"] != "" {
		return "", fmt.Errorf("foreign application entry")
	}
	if !matchesTenant(ns, b.OwnerUID) || ns.Name != r.Namespace || r.Spec.Upstream.ServiceNamespace != "" && r.Spec.Upstream.ServiceNamespace != ns.Name || r.Spec.Upstream.PortName != "" || r.Annotations["gateway.olares.io/extauth-user"] != b.Owner {
		return "", fmt.Errorf("unexpected application authority")
	}
	i, err := installedApp(ctx, c, ns)
	if err != nil {
		return "", err
	}
	app := &i.app

	a := app.Spec
	if app.Name != owner.Name || app.UID != owner.UID || a.Owner != b.Owner {
		return "", fmt.Errorf("unregistered application owner")
	}
	var svc core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: r.Spec.Upstream.ServiceName}, &svc); err != nil {
		return "", err
	}
	var found bool
	for i, e := range a.Entrances {
		if gateway.ResourceNameForEntranceApp(strings.ToLower(a.Appid), e.Name) != r.Name {
			continue
		}
		if found || e.Host != svc.Name || e.Port != r.Spec.Upstream.Port {
			return "", fmt.Errorf("unexpected entrance target")
		}
		var expected []string
		var err error
		if appcfg.IsShared(app) {
			viewers, listErr := gateway.ListViewerTenants(ctx, c)
			if listErr != nil {
				klog.Errorf("gateway: list viewers failed: %v", listErr)
				return "", listErr
			}
			expected, _, err = gateway.SharedViewerAuthorities(app, i, viewers)
		} else {
			expected, err = gateway.ApplicationAuthorities(app, i, b.Zone)
		}
		if err != nil || !gateway.HostSetsEqual(expected, r.Spec.HostPatterns) {
			return "", fmt.Errorf("unregistered entrance host")
		}
		found = true
	}
	if !found || !slices.ContainsFunc(svc.Spec.Ports, func(p core.ServicePort) bool { return p.Port == r.Spec.Upstream.Port && p.Protocol == core.ProtocolTCP }) {
		return "", fmt.Errorf("missing application entrance")
	}
	if err := i.primary(ctx, c); err != nil {
		return "", err
	}
	b.Backend, err = i.backend(ctx, c, ns, &svc, r)
	return svc.UID, err
}
