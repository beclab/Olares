package routecontrol

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"github.com/beclab/Olares/framework/app-service/pkg/users/activeusers"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The manager retains the manifest while the application controller defaults
// an omitted authLevel to private. Preserve every non-empty value for validation.
func entranceAuthLevel(level string) string {
	return cmp.Or(level, constants.AuthorizationLevelOfPrivate)
}

// Browser entrances use the tenant session. Service callers retain their
// separate in-cluster JWT route. Derive every host from the installed release.
func applicationRoute(ns *core.Namespace, a *app.Application, m *app.ApplicationManager, r *srr.SharedRouteRegistry, b EntryBinding) (entryPlan, error) {
	bad := func() (entryPlan, error) { return entryPlan{}, errPrivateRelease }
	owner := meta.GetControllerOf(r)
	if !applicationNamespace(ns.Name) || ns.DeletionTimestamp != nil || ns.UID == "" || ns.Status.Phase != core.NamespaceActive ||
		ns.Name != r.Namespace || ns.Labels[NamespaceOwnerLabel] != b.Owner || ns.Labels[constants.ApplicationInstallUserLabel] != b.Owner ||
		appcfg.IsShared(ns) || appcfg.IsShared(a) || a.Spec.IsSysApp || b.Owner == "" || b.OwnerUID == "" || b.CreatorUID != "" ||
		a.UID == "" || a.DeletionTimestamp != nil || a.Spec.Owner != b.Owner || a.Spec.Namespace != ns.Name ||
		a.Name != app.AppResourceName(a.Spec.Name, ns.Name) || m.Name != a.Name || m.UID == "" || m.DeletionTimestamp != nil ||
		m.Spec.Type != app.App || m.Spec.AppNamespace != ns.Name || m.Spec.AppOwner != b.Owner || m.Spec.AppName != a.Spec.Name ||
		r.UID == "" || r.Generation < 1 || r.DeletionTimestamp != nil || len(r.OwnerReferences) != 1 || owner == nil || owner.Kind != "Application" || owner.APIVersion != "app.bytetrade.io/v1alpha1" || owner.UID != a.UID || owner.Name != a.Name ||
		r.Annotations["gateway.olares.io/extauth-user"] != b.Owner || r.Spec.EntranceClass != srr.EntranceClassApplication || r.Spec.RouteMode != srr.RouteModeGateway ||
		r.Spec.Upstream.ServiceNamespace != "" && r.Spec.Upstream.ServiceNamespace != ns.Name || r.Spec.Upstream.PortName != "" {
		return bad()
	}
	var cfg appcfg.ApplicationConfig
	if json.Unmarshal([]byte(m.Spec.Config), &cfg) != nil || cfg.IsShared() {
		return bad()
	}
	for i, e := range a.Spec.Entrances {
		if r.Name != gateway.ResourceNameForEntranceApp(strings.ToLower(a.Spec.Appid), e.Name) {
			continue
		}
		if !declaredEntrance(&cfg, a, e) ||
			e.Host != r.Spec.Upstream.ServiceName || e.Port != r.Spec.Upstream.Port {
			return bad()
		}
		hosts, err := gateway.ApplicationAuthorities(a, i, b.Zone)
		if err != nil || len(hosts) == 0 || !gateway.HostSetsEqual(hosts, r.Spec.HostPatterns) {
			return bad()
		}
		return compileViewerRoute(r, b.Owner, hosts, r.Name, r.Name+"-l4-authz", r.Name+"-entry-auth"), nil
	}
	return bad()
}

func applicationPlan(ctx context.Context, c client.Client, ns *core.Namespace, r *srr.SharedRouteRegistry) (entryPlan, error) {
	bad := func() (entryPlan, error) { return entryPlan{}, errPrivateRelease }
	pin := os.Getenv("TRAFFIC_ENTRY_UID")
	owner := meta.GetControllerOf(r)
	if pin == "" || owner == nil || ns == nil || ns.UID == "" || ns.Annotations[installationKey] != pin || ns.Labels["access.olares.io/network-uid"] != string(ns.UID) {
		return bad()
	}
	var a app.Application
	var manager app.ApplicationManager
	key := client.ObjectKey{Name: owner.Name}
	if c.Get(ctx, key, &a) != nil || c.Get(ctx, key, &manager) != nil {
		return bad()
	}
	b, user, err := entryOwnerState(ctx, c, a.Spec.Owner)
	if err != nil || !activeusers.IsActivated(user) {
		return bad()
	}
	plan, err := applicationRoute(ns, &a, &manager, r, b)
	if err != nil {
		return bad()
	}
	var tenant core.ConfigMap
	var space core.Namespace
	if c.Get(ctx, client.ObjectKey{Name: "user-space-" + b.Owner}, &space) != nil || space.UID == "" || space.DeletionTimestamp != nil ||
		c.Get(ctx, client.ObjectKey{Namespace: entryControl, Name: "entry-" + space.Name}, &tenant) != nil ||
		tenant.UID == "" || tenant.DeletionTimestamp != nil || tenant.Annotations[installationKey] != pin ||
		tenant.Annotations[ownerPin] != string(user.UID) || tenant.Annotations[namespacePin] != string(space.UID) {
		return bad()
	}
	var svc core.Service
	if c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: r.Spec.Upstream.ServiceName}, &svc) != nil ||
		!releaseObject(&svc, a.Spec.Name) || svc.Spec.Type != core.ServiceTypeClusterIP || svc.Spec.ClusterIP == core.ClusterIPNone || svc.Spec.PublishNotReadyAddresses || len(svc.Spec.ExternalIPs) != 0 || len(svc.Spec.Selector) == 0 {
		return bad()
	}
	var transport net.NetworkPolicy
	if c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: "mesh-inbound"}, &transport) != nil ||
		!ownedTransport(&transport, ns.UID, pin) ||
		!(reflect.DeepEqual(transport.Spec, network.GatewayTransport(svc.Spec.Selector)) || reflect.DeepEqual(transport.Spec, network.GatewayTransport(map[string]string{}))) {
		return bad()
	}
	ready, err := meshedEndpoints(ctx, c, &svc, r.Spec.Upstream, func(p *core.Pod) error {
		var selector map[string]string
		_, e := backendController(ctx, c, p, ns, a.Spec.Name, &selector)
		return e
	}, nil)
	if err != nil || !ready || entryGatewayReady(ctx, c, true) != nil {
		return bad()
	}
	auth, err := readyReceiver(ctx, c, authNamespace, authBackend, 9091)
	if err != nil || auth == "" {
		return bad()
	}
	grant := new(unstructured.Unstructured)
	grant.SetGroupVersionKind(referenceGrantGVK)
	grant.SetNamespace(authNamespace)
	grant.SetName("entry-auth-" + ns.Name)
	grant.SetAnnotations(map[string]string{installationKey: pin, namespacePin: string(ns.UID), ownerPin: string(user.UID), managerPin: string(manager.UID), authPin: string(auth)})
	grant.SetOwnerReferences([]meta.OwnerReference{{APIVersion: "app.bytetrade.io/v1alpha1", Kind: "ApplicationManager", Name: manager.Name, UID: manager.UID}})
	grant.Object["spec"] = entryGrantSpec(ns.Name)
	if err = ensurePrivateObject(ctx, c, grant); err != nil {
		return entryPlan{}, err
	}
	if grant.GetUID() == "" {
		return bad()
	}
	if ns.Labels[entryNamespaceLabel] != "true" {
		ns.Labels[entryNamespaceLabel] = "true"
		if err = c.Update(ctx, ns); err != nil {
			return entryPlan{}, err
		}
	}
	return plan, nil
}
