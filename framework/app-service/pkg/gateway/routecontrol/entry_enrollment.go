package routecontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	gateway "github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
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

// Only platform workloads with a fixed receiving identity can enroll
// automatically. An application cannot authorize its own arbitrary upstream.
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
func enrollGrant(ctx context.Context, c client.Client, ns *core.Namespace, owner EntryBinding, pin, auth types.UID, now time.Time, previous access.EntryRoutes) (access.EntryRoutes, error) {
	grant, err := boundReceiverGrant(ctx, c, ns, owner, pin, authNamespace, "entry-auth-"+ns.Name, entryGrantSpec(ns.Name))
	if err != nil {
		return nil, err
	}
	a := grant.GetAnnotations()
	next := map[string]string{access.InstallationKey: string(pin), entryOwnerKey: string(owner.OwnerUID)}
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
		if r.Spec.EntranceClass == srr.EntranceClassShared && strings.HasPrefix(r.Name, "shared-") {
			if r.UID != "" && (previous[r.Name] == r.UID || sharedRegistration(ctx, c, r)) {
				ids[r.Name] = r.UID
			}
			continue
		}
		_, fixed := systems[r.Name]
		tenantSpace := ns.Name == "user-space-"+owner.Owner
		if fixed != tenantSpace || r.UID == "" || !fixed && r.Spec.EntranceClass != srr.EntranceClassApplication {
			continue
		}
		// Preserve only an already enrolled UID during withdrawal. A matching
		// name or a copied label cannot enroll a new writer.
		if previous[r.Name] == r.UID {
			ids[r.Name] = r.UID
		}
		uid, err := routeReceiver(ctx, c, r, owner)
		if err != nil {
			if !apierrors.IsNotFound(err) {
				klog.ErrorS(err, "Entry receiver not enrolled", "namespace", ns.Name, "route", r.Name)
			}
			continue
		}
		b := owner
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
		b.Until = now.Add(5 * time.Minute).UTC()
		if _, err = b.compileWithGrants(r, now, func(name string) (access.SystemRelease, error) { return access.ReadGatewayRelease(ctx, c, pin, name) }); err != nil {
			continue
		}
		ids[r.Name] = r.UID
		key := access.Group + "/" + string(r.UID)
		var old EntryBinding
		if json.Unmarshal([]byte(a[key]), &old) == nil && old.Until.After(now.Add(2*time.Minute)) && !old.Until.After(b.Until) {
			prior := b
			prior.Until = old.Until
			if old == prior {
				next[key] = a[key]
				continue
			}
		}
		data, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		next[key] = string(data)
	}
	// Preserve unrelated annotations, never a stale route binding.
	for k, v := range a {
		if !strings.HasPrefix(k, access.Group+"/") {
			next[k] = v
		}
	}
	if !maps.Equal(next, a) {
		grant.SetAnnotations(next)
		if err = c.Update(ctx, grant); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func entryTenant(ctx context.Context, c client.Client, name, scope string, pin, auth types.UID, now time.Time, previous access.EntryRoutes) (access.EntryRoutes, error) {
	var ns core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
		return nil, err
	}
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
	if ns.Labels[entryNamespaceLabel] != "true" {
		ns.Labels[entryNamespaceLabel] = "true"
		if err = c.Update(ctx, &ns); err != nil {
			return nil, err
		}
	}
	return enrollGrant(ctx, c, &ns, b, pin, auth, now, previous)
}

// SyncSystemEntries runs in admission, never in the route writer. The caller
// persists the resulting scope and its guard together with the normal handoff.
func SyncSystemEntries(ctx context.Context, c client.Client, control *core.Namespace, names map[string]string, now time.Time) error {
	if control.UID == "" || control.Name != access.Namespace || control.DeletionTimestamp != nil || now.IsZero() {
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
	if err = c.Get(ctx, client.ObjectKey{Namespace: authNamespace, Name: "app-service-runtime"}, &sa); err != nil {
		return err
	}
	if sa.UID == "" || sa.DeletionTimestamp != nil {
		return fmt.Errorf("invalid Entry writer")
	}
	hosts, err := entryHosts(ctx, c, control.UID)
	if err != nil {
		return err
	}
	routes := map[string]access.EntryRoutes{}
	if raw := control.Annotations[access.Group+"/entry-routes"]; raw != "" {
		if err = json.Unmarshal([]byte(raw), &routes); err != nil || routes == nil {
			return fmt.Errorf("invalid prior Entry registrations")
		}
	}
	for name := range routes {
		if _, ok := names[name]; !ok {
			delete(routes, name)
		}
	}
	for name, v := range names {
		if strings.HasPrefix(name, "os-") || strings.HasPrefix(name, "user-system-") {
			continue
		}
		ids, err := entryTenant(ctx, c, name, v, control.UID, auth, now, routes[name])
		if err != nil {
			// A pending tenant may not delay admission or renewal for its peers.
			klog.ErrorS(err, "System Entry pending", "namespace", name)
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
	data, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	if control.Annotations == nil {
		control.Annotations = map[string]string{}
	}
	control.Annotations[access.Group+"/entry-routes"] = string(data)
	control.Annotations[access.Group+"/entry-writer"] = string(sa.UID)
	control.Annotations[access.Group+"/entry-hosts"] = strings.Join(hosts, ",")
	return nil
}

// Bind application entrances to the installed workload, independently of
// the SRR writer. Replacing the account or backing controller revokes it.
func routeReceiver(ctx context.Context, c client.Reader, r *srr.SharedRouteRegistry, b EntryBinding) (types.UID, error) {
	if target, fixed := systems[r.Name]; fixed {
		if r.Labels[ManagedByLabel] != ManagedByValue || r.Labels["gateway.olares.io/system-plane"] != "true" {
			return "", fmt.Errorf("foreign system entry")
		}
		return receiverUID(ctx, c, r.Namespace, target.service, target.port)
	}
	owner := meta.GetControllerOf(r)
	if b.CreatorUID != "" || owner == nil || len(r.OwnerReferences) != 1 || owner.Kind != "Application" || owner.APIVersion != application.GroupVersion.String() || owner.UID == "" ||
		r.Labels["app.kubernetes.io/managed-by"] != "app-service" || r.Labels["gateway.olares.io/system-plane"] != "" {
		return "", fmt.Errorf("foreign application entry")
	}
	var app application.Application
	if err := c.Get(ctx, client.ObjectKey{Name: owner.Name}, &app); err != nil {
		return "", err
	}
	a := app.Spec
	if app.UID != owner.UID || app.DeletionTimestamp != nil || a.IsSysApp || a.Owner != b.Owner || a.Namespace != r.Namespace || a.DeploymentName == "" || app.Name != application.AppResourceName(a.Name, r.Namespace) {
		return "", fmt.Errorf("unregistered application owner")
	}
	var svc core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: r.Spec.Upstream.ServiceName}, &svc); err != nil {
		return "", err
	}
	if svc.UID == "" || svc.DeletionTimestamp != nil || svc.Spec.Type != core.ServiceTypeClusterIP || svc.Spec.PublishNotReadyAddresses || len(svc.Spec.Selector) == 0 {
		return "", fmt.Errorf("unbound application service")
	}
	var found bool
	for i, e := range a.Entrances {
		if gateway.ResourceNameForEntranceApp(strings.ToLower(a.Appid), e.Name) != r.Name {
			continue
		}
		if found || e.Host != svc.Name || e.Port != r.Spec.Upstream.Port {
			return "", fmt.Errorf("unexpected entrance target")
		}
		expected, err := gateway.ApplicationAuthorities(&app, i, b.Zone)
		if err != nil || !slices.Equal(expected, r.Spec.HostPatterns) {
			return "", fmt.Errorf("unregistered entrance host")
		}
		found = true
	}
	if !found || !slices.ContainsFunc(svc.Spec.Ports, func(p core.ServicePort) bool { return p.Port == r.Spec.Upstream.Port && p.Protocol == core.ProtocolTCP }) {
		return "", fmt.Errorf("missing application entrance")
	}
	var d apps.Deployment
	var s apps.StatefulSet
	key := client.ObjectKey{Namespace: r.Namespace, Name: a.DeploymentName}
	var pod *core.PodTemplateSpec
	var uid types.UID
	var selector *meta.LabelSelector
	if err := c.Get(ctx, key, &d); err == nil && d.DeletionTimestamp == nil {
		pod, uid, selector = &d.Spec.Template, d.UID, d.Spec.Selector
	} else if apierrors.IsNotFound(err) {
		if err = c.Get(ctx, key, &s); err != nil {
			return "", err
		}
		if s.DeletionTimestamp == nil {
			pod, uid, selector = &s.Spec.Template, s.UID, s.Spec.Selector
		}
	} else if err != nil {
		return "", err
	}
	if pod == nil || uid == "" || string(uid) != app.Annotations[access.WorkloadKey] || selector == nil || len(selector.MatchExpressions) > 0 ||
		!maps.Equal(svc.Spec.Selector, selector.MatchLabels) || pod.Spec.HostNetwork || pod.Annotations["linkerd.io/inject"] != "enabled" {
		return "", fmt.Errorf("unbound application workload")
	}
	var sa core.ServiceAccount
	key.Name = app.Annotations[access.AccountNameKey]
	if key.Name == "" || key.Name == "default" || pod.Spec.ServiceAccountName != key.Name {
		return "", fmt.Errorf("invalid application identity")
	}
	if err := c.Get(ctx, key, &sa); err != nil {
		return "", err
	}
	if sa.UID == "" || sa.DeletionTimestamp != nil || string(sa.UID) != app.Annotations[access.AccountKey] {
		return "", fmt.Errorf("application account changed")
	}
	return svc.UID, nil
}
