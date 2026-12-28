package routecontrol

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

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
		if !declaredEntrance(&cfg, e) || e.Host == "" || e.Host != r.Spec.Upstream.ServiceName || e.Port < 1 || e.Port > 65535 || e.Port != r.Spec.Upstream.Port {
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
	if pin == "" || owner == nil {
		return bad()
	}
	var a app.Application
	var manager app.ApplicationManager
	key := client.ObjectKey{Name: owner.Name}
	if c.Get(ctx, key, &a) != nil || c.Get(ctx, key, &manager) != nil {
		return bad()
	}
	b, user, err := entryOwnerState(ctx, c, a.Spec.Owner)
	if err != nil || user.Status.State != iam.UserActive {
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
	if err = ensurePrivateObject(ctx, c, grant); err != nil || grant.GetUID() == "" {
		return bad()
	}
	if err = ensureApplicationIngress(ctx, c, r, svc.Spec.Selector); err != nil {
		return bad()
	}
	if ns.Labels[entryNamespaceLabel] != "true" {
		ns.Labels[entryNamespaceLabel] = "true"
		if err = c.Update(ctx, ns); err != nil {
			return bad()
		}
	}
	return plan, nil
}

// Admit only the gateway proxy to this Service's meshed Pods.
func ensureApplicationIngress(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, selector map[string]string) error {
	dst := maps.Clone(selector)
	dst["linkerd.io/control-plane-ns"] = "os-mesh"
	port := intstr.FromInt32(4143)
	tcp := core.ProtocolTCP
	peer := net.NetworkPolicyPeer{
		NamespaceSelector: &meta.LabelSelector{MatchLabels: map[string]string{core.LabelMetadataName: defaultGatewayNS}},
		PodSelector:       &meta.LabelSelector{MatchLabels: map[string]string{"gateway.envoyproxy.io/owning-gateway-name": defaultGatewayName, "gateway.envoyproxy.io/owning-gateway-namespace": defaultGatewayNS, "app.kubernetes.io/component": "proxy", "app.kubernetes.io/managed-by": "envoy-gateway", "linkerd.io/control-plane-ns": "os-mesh"}},
	}
	want := &net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Namespace: r.Namespace, Name: "entry-" + r.Name, OwnerReferences: []meta.OwnerReference{*meta.NewControllerRef(r, srr.GroupVersion.WithKind("SharedRouteRegistry"))}}, Spec: net.NetworkPolicySpec{
		PodSelector: meta.LabelSelector{MatchLabels: dst}, PolicyTypes: []net.PolicyType{net.PolicyTypeIngress},
		Ingress: []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{peer}, Ports: []net.NetworkPolicyPort{{Protocol: &tcp, Port: &port}}}},
	}}
	var current net.NetworkPolicy
	err := c.Get(ctx, client.ObjectKeyFromObject(want), &current)
	if apierrors.IsNotFound(err) {
		return c.Create(ctx, want)
	}
	if err != nil || !meta.IsControlledBy(&current, r) || current.DeletionTimestamp != nil {
		return errPrivateRelease
	}
	if reflect.DeepEqual(current.Spec, want.Spec) {
		return nil
	}
	current.Spec = want.Spec
	return c.Update(ctx, &current)
}
