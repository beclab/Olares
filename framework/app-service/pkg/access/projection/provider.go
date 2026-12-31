package projection

import (
	"context"
	"maps"
	"net/netip"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The node CLI has no mesh identity. Provider still authenticates the original
// SA token and authorizes the API path. Never exempt the shared provider port.
func (w Worker) provider(ctx context.Context, plan *Installation, mesh *Output) ([]unstructured.Unstructured, error) {
	control, err := w.Registry.VerifyExecutor(ctx, w.Installation, w.Executor)
	if err != nil {
		return nil, err
	}
	nodes, err := w.Registry.Client.CoreV1().Nodes().List(ctx, meta.ListOptions{})
	if err != nil || nodes.Continue != "" || nodes.RemainingItemCount != nil && *nodes.RemainingItemCount != 0 {
		return nil, access.InventoryError("provider node inventory", err)
	}
	mesh.addProbes(plan.probes, nodeNetworks(nodes))
	out := providerRoutes(control, nodes)
	for _, l := range plan.Listeners {
		if l.Namespace != "os-framework" || len(l.Selector) != 1 {
			continue
		}
		var routes []unstructured.Unstructured
		switch {
		case l.Port == 9091 && l.Selector["app"] == "authelia-backend":
			routes, err = w.tokenVerification(ctx, l, nodes, plan.probes...)
		case l.Port == 18080 && l.Selector["app"] == "system-provider":
			routes, err = w.searchSources(ctx)
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, routes...)
	}
	return out, nil
}

func providerRoutes(control *core.Namespace, nodes *core.NodeList) []unstructured.Unstructured {
	const ns = "os-framework"
	const server = "system-provider"
	parent := object{"group": policyGroup, "kind": "Server", "name": server}
	out := []unstructured.Unstructured{resource(policyGroup+"/v1beta3", "Server", ns, server, object{
		"port": int64(28080), "accessPolicy": "deny", "proxyProtocol": "unknown",
		"podSelector": object{"matchLabels": object{"app": server}},
	})}
	add := func(name, kind string, rule, auth object) {
		out = append(out, authorizedRoute(ns, parent, name, kind, rule, auth)...)
	}
	add("provider-mesh", "MeshTLSAuthentication", object{"matches": []any{object{"path": object{"type": "PathPrefix", "value": "/"}}}}, object{"identities": []any{"*.serviceaccount.identity.os-mesh.cluster.local"}})
	addr, err := netip.ParseAddr(control.Annotations[access.Group+"/entry-hosts"])
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() || nodes.Continue != "" || nodes.RemainingItemCount != nil && *nodes.RemainingItemCount != 0 {
		return out
	}
	var matched bool
	for _, node := range nodes.Items {
		for _, ip := range node.Status.Addresses {
			if ip.Type != core.NodeInternalIP || ip.Address != addr.String() {
				continue
			}
			if matched || node.UID == "" || node.DeletionTimestamp != nil || string(node.UID) != control.Annotations[access.Group+"/entry-node-uid"] {
				return out
			}
			matched = true
		}
	}
	if matched {
		match := object{"method": "POST", "path": object{"type": "RegularExpression", "value": "^/cli/api/reset/[a-z0-9]([-a-z0-9]*[a-z0-9])?/password$"},
			"headers": []any{object{"type": "Exact", "name": "X-Forwarded-Host", "value": "auth-provider-svc.os-framework:28080"}}}
		add("provider-cli-reset", "NetworkAuthentication", object{"matches": []any{match}}, object{"networks": []any{object{"cidr": addr.String() + "/32"}}})
	}
	return out
}

func authorizedRoute(ns string, parent object, name, kind string, rule, auth object) []unstructured.Unstructured {
	return []unstructured.Unstructured{
		resource(gatewayGroup+"/v1", "HTTPRoute", ns, name, object{"parentRefs": []any{parent}, "rules": []any{rule}}),
		resource(policyGroup+"/v1alpha1", kind, ns, name, auth),
		routeAuthorization(ns, name, name, kind),
	}
}

func addHost(cidrs map[string]bool, raw string) {
	if ip, err := netip.ParseAddr(raw); err == nil && ip.IsGlobalUnicast() && !ip.Is4In6() && ip.Zone() == "" {
		cidrs[netip.PrefixFrom(ip, ip.BitLen()).String()] = true
	}
}

func nodeNetworks(nodes *core.NodeList) map[string]bool {
	if nodes == nil || nodes.Continue != "" || nodes.RemainingItemCount != nil && *nodes.RemainingItemCount != 0 {
		return nil
	}
	cidrs := map[string]bool{}
	for _, n := range nodes.Items {
		if n.UID != "" && n.DeletionTimestamp == nil {
			for _, a := range n.Status.Addresses {
				if a.Type == core.NodeInternalIP {
					addHost(cidrs, a.Address)
				}
			}
		}
	}
	return cidrs
}

func networksFor(cidrs map[string]bool) []any {
	networks := make([]any, 0, len(cidrs))
	for _, cidr := range slices.Sorted(maps.Keys(cidrs)) {
		networks = append(networks, object{"cidr": cidr})
	}
	return networks
}

// Partial IP inventories cannot replace a previously verified source set.
func (w Worker) providerPods(ctx context.Context, ns, app string) ([]core.Pod, error) {
	pods, err := w.Registry.Client.CoreV1().Pods(ns).List(ctx, meta.ListOptions{LabelSelector: "app=" + app})
	if err != nil || pods.Continue != "" || pods.RemainingItemCount != nil && *pods.RemainingItemCount != 0 {
		err = access.InventoryError("provider pod inventory", err)
		if access.RetryableAPIError(err) {
			return nil, err
		}
		return nil, nil
	}
	return pods.Items, nil
}

// The daemon, Headscale and Zot have no proxy. Only Headscale waits for
// session takeover before starting its token verification client.
func (w Worker) tokenVerification(ctx context.Context, l Listener, nodes *core.NodeList, probes ...Grant) ([]unstructured.Unstructured, error) {
	cidrs := nodeNetworks(nodes)
	if cidrs == nil {
		return nil, nil
	}
	// addProbes installs the shared route only with a complete node inventory.
	var readyRoute string
	if len(cidrs) != 0 {
		for _, p := range probes {
			if p.Listener.name() == l.name() && p.Match.Method == "GET" && p.Match.Path == "/readyz" {
				readyRoute = p.routeName()
				break
			}
		}
	}
	headscale := map[string]bool{}
	k := w.Registry.Client.CoreV1()
	for _, src := range []struct{ ns, app, sa string }{
		{"os-network", "headscale", "headscale-dns-renderer"},
		{"os-platform", "zot", "zauth"},
	} {
		uid := w.sources[src.ns]
		if uid == "" {
			continue
		}
		ns, err := k.Namespaces().Get(ctx, src.ns, meta.GetOptions{})
		if access.RetryableAPIError(err) {
			return nil, err
		}
		if err != nil || ns.UID != uid || ns.DeletionTimestamp != nil || ns.Annotations[access.Installation] != string(w.Installation) || ns.Labels[access.Group+"/network-uid"] != string(uid) {
			continue
		}
		pods, err := w.providerPods(ctx, src.ns, src.app)
		if err != nil {
			return nil, err
		}
		for _, p := range pods {
			if p.UID == "" || p.DeletionTimestamp != nil || p.Spec.HostNetwork || p.Spec.ServiceAccountName != src.sa || p.Status.Phase != core.PodRunning {
				continue
			}
			for _, addr := range p.Status.PodIPs {
				addHost(cidrs, addr.IP)
				if src.app == "headscale" && readyRoute != "" {
					addHost(headscale, addr.IP)
				}
			}
		}
	}
	if len(cidrs) == 0 {
		return nil, nil
	}
	parent := object{"group": policyGroup, "kind": "Server", "name": l.name()}
	match := object{"method": "POST", "path": object{"type": "Exact", "value": "/auth/token/verify"}}
	routes := authorizedRoute(l.Namespace, parent, "auth-token-verify", "NetworkAuthentication", object{"matches": []any{match}}, object{"networks": networksFor(cidrs)})
	if len(headscale) > 0 {
		const name = "headscale-auth-ready"
		routes = append(routes,
			resource(policyGroup+"/v1alpha1", "NetworkAuthentication", l.Namespace, name, object{"networks": networksFor(headscale)}),
			routeAuthorization(l.Namespace, name, readyRoute, "NetworkAuthentication"))
	}
	return routes, nil
}

// Search3's clients send plain HTTP. Bind the two source queries to the
// running Pods of this Helm deployment, never to the shared os-internal SA.
// A missing or changing deployment withdraws only these two queries.
func (w Worker) searchSources(ctx context.Context) ([]unstructured.Unstructured, error) {
	const ns, name = "os-framework", "search3-sources"
	k := w.Registry.Client
	dep, err := k.AppsV1().Deployments(ns).Get(ctx, "search3", meta.GetOptions{})
	if access.RetryableAPIError(err) {
		return nil, err
	}
	if err != nil || dep.UID == "" || dep.DeletionTimestamp != nil || !helmOwned(dep, ns, ns) ||
		dep.Spec.Template.Labels["app"] != "search3" || dep.Spec.Template.Spec.ServiceAccountName != "os-internal" {
		return nil, nil
	}
	pods, err := w.providerPods(ctx, ns, "search3")
	if err != nil {
		return nil, err
	}
	cidrs := map[string]bool{}
	for i := range pods {
		pod := &pods[i]
		ref := meta.GetControllerOf(pod)
		if pod.UID == "" || pod.DeletionTimestamp != nil || pod.Spec.HostNetwork || pod.Status.Phase != core.PodRunning ||
			pod.Spec.ServiceAccountName != "os-internal" || ref == nil || ref.Kind != "ReplicaSet" || ref.UID == "" {
			continue
		}
		rs, err := k.AppsV1().ReplicaSets(ns).Get(ctx, ref.Name, meta.GetOptions{})
		if access.RetryableAPIError(err) {
			return nil, err
		}
		if err != nil || rs.UID != ref.UID || rs.DeletionTimestamp != nil || !meta.IsControlledBy(rs, dep) {
			continue
		}
		for _, ip := range pod.Status.PodIPs {
			addHost(cidrs, ip.IP)
		}
	}
	if len(cidrs) == 0 {
		return nil, nil
	}
	parent := object{"group": policyGroup, "kind": "Server", "name": name}
	server := resource(policyGroup+"/v1beta3", "Server", ns, name, object{
		"port": int64(18081), "accessPolicy": "deny", "proxyProtocol": "unknown",
		"podSelector": object{"matchLabels": object{"app": "system-provider"}},
	})
	rule := object{"matches": []any{
		object{"method": "GET", "path": object{"type": "Exact", "value": "/app-store/api/v2/market/search"}},
		object{"method": "POST", "path": object{"type": "Exact", "value": "/api/search/sync_search/"}},
	}}
	return append([]unstructured.Unstructured{server}, authorizedRoute(ns, parent, name, "NetworkAuthentication", rule, object{"networks": networksFor(cidrs)})...), nil
}
