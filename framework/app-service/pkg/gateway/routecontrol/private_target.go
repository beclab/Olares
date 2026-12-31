package routecontrol

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/sharedreceiver"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type privateTarget struct {
	installation types.UID
	service      string
	port         int32
}

// bind changes only the business policy and target. The L4 session probe
// must never issue an assertion or receive a copy of the application ticket.
func (t privateTarget) bind(p *entryPlan, r *srr.SharedRouteRegistry, v gateway.ViewerTenant) error {
	for _, part := range []string{v.Name, string(v.UID), r.Namespace, r.Name, string(t.installation)} {
		if len(validation.IsDNS1123Label(part)) != 0 {
			return errors.New("invalid shared verification path")
		}
	}
	path := fmt.Sprintf("%s/shared/%s/%s/%s/%s/%s", verifyPath, v.Name, v.UID, r.Namespace, r.Name, t.installation)
	http, ok, err := unstructured.NestedMap(p.policy.Object, "spec", "extAuth", "http")
	if err != nil || !ok {
		return errors.New("missing shared verification policy")
	}
	http["pathOverride"] = path
	http["headersToBackend"] = []any{"cookie", "x-olares-client-auth", "x-olares-user-assertion"}
	if err = unstructured.SetNestedMap(p.policy.Object, http, "spec", "extAuth", "http"); err != nil {
		return err
	}
	rules, ok, err := unstructured.NestedSlice(p.business.Object, "spec", "rules")
	if err != nil || !ok || len(rules) != 1 {
		return errors.New("unexpected shared business rules")
	}
	rule, ok := rules[0].(map[string]any)
	if !ok {
		return errors.New("invalid shared business rule")
	}
	rule["backendRefs"] = []any{entryBackend(r.Namespace, t.service, t.port)}
	return unstructured.SetNestedSlice(p.business.Object, rules, "spec", "rules")
}

// PrivateCandidate contains desired resources only. The original registration
// and current gateway routes are never modified during preparation.
type PrivateCandidate struct {
	plan        entryPlan
	source      types.UID
	sourceName  string
	sourcePort  int32
	accountName string
	accountUID  types.UID
	until       time.Time
	Receiver    *sharedreceiver.Deployment
	Resources   []*unstructured.Unstructured
}

// PreparePrivate builds an offline candidate from the enrolled backend, the
// current viewer inventory and trusted public keys. Callers must not publish
// it before network isolation and loaded listener receipts are verified.
func (b EntryBinding) PreparePrivate(now, until time.Time, r *srr.SharedRouteRegistry, a *app.Application, source *core.Service, account *core.ServiceAccount, viewers []gateway.ViewerTenant, listen int32, keys map[string]ed25519.PublicKey) (*PrivateCandidate, error) {
	invalid := errors.New("invalid private shared binding")
	if r == nil || a == nil || source == nil || account == nil ||
		r.Namespace != a.Spec.Namespace || !appcfg.IsShared(a) || a.Spec.IsSysApp || a.DeletionTimestamp != nil ||
		a.UID == "" || a.UID != b.Backend.Application || a.Spec.Owner != b.Owner || b.Registry != r.Name || b.Backend.Controller == "" || b.Backend.Account == "" ||
		account.UID != b.Backend.Account || account.Namespace != r.Namespace || account.DeletionTimestamp != nil ||
		source.Name != r.Spec.Upstream.ServiceName || source.UID != b.ServiceUID {
		return nil, invalid
	}
	if _, system := systems[r.Name]; system {
		return nil, invalid
	}
	if r.UID == "" || r.DeletionTimestamp != nil || r.Spec.RouteMode != srr.RouteModeGateway || r.Spec.EntranceClass != srr.EntranceClassApplication || b.Generation != r.Generation || b.Generation < 1 || b.OwnerUID == "" || b.NamespaceUID == "" || b.AuthUID == "" || b.GrantUID == "" || r.Annotations["gateway.olares.io/extauth-user"] != b.Owner || !meta.IsControlledBy(r, a) || source.Namespace != r.Namespace || r.Spec.Upstream.ServiceNamespace != "" && r.Spec.Upstream.ServiceNamespace != r.Namespace {
		return nil, invalid
	}
	index := -1
	for n, entrance := range a.Spec.Entrances {
		if gateway.ResourceNameForEntranceApp(strings.ToLower(a.Spec.Appid), entrance.Name) == r.Name {
			if index != -1 {
				return nil, invalid
			}
			index = n
		} else if entrance.Host == source.Name {
			// A shared backend requires a combined receiver contract.
			return nil, invalid
		}
	}
	if index < 0 {
		return nil, invalid
	}
	e := a.Spec.Entrances[index]
	if entranceAuthLevel(e.AuthLevel) != constants.AuthorizationLevelOfPrivate || e.Host != source.Name || e.Port != r.Spec.Upstream.Port {
		return nil, invalid
	}
	union, routes, err := gateway.SharedViewerAuthorities(a, index, viewers)
	if err != nil || !gateway.HostSetsEqual(union, r.Spec.HostPatterns) {
		return nil, invalid
	}
	binding := sharedreceiver.Binding{Installation: string(a.UID), Entry: r.Name, Namespace: r.Namespace, Application: a.Spec.Name, Listen: listen, Backend: b.Backend.Listener.Port, Until: until, Hosts: map[string]sharedreceiver.Principal{}, Keys: keys}
	// Match Auth's wizard-only ephemeral ACL. Keep these hosts in the
	// conflict check, but never let one activating account block all viewers.
	eligible := routes[:0]
	for _, route := range routes {
		v := route.Viewer
		if v.UID == "" || v.Ephemeral != (v.CreatorUID != "") || v.UID == v.CreatorUID {
			return nil, invalid
		}
		if v.Ephemeral || !v.Active {
			continue
		}
		eligible = append(eligible, route)
		for _, host := range route.Hosts {
			binding.Hosts[host] = sharedreceiver.Principal{Name: v.Name, UID: string(v.UID)}
		}
	}
	deployment, err := binding.Prepare(now, source, e.Port, b.ServiceUID, a.UID, account.Name)
	if err != nil {
		return nil, err
	}
	if b.Backend.Manager != "" {
		if err := deployment.BindManager(b.Backend.Manager, source.UID); err != nil {
			return nil, err
		}
	}
	target := privateTarget{installation: a.UID, service: deployment.Service.Name, port: listen}
	p, err := compileViewerSets(r, b, eligible, &target)
	if err != nil {
		return nil, err
	}
	if len(desiredEntryNames(p)) != 3*len(eligible) {
		return nil, invalid
	}
	out := &PrivateCandidate{plan: p, Receiver: deployment, source: source.UID, sourceName: source.Name, sourcePort: e.Port, accountName: account.Name, accountUID: account.UID, until: until}
	for _, set := range p.sets() {
		out.Resources = append(out.Resources, set.auth, set.policy, set.business)
	}
	return out, nil
}

// PrivateReceipt is supplied by a trusted observer after positive and
// negative probes. A Pod label or a TCP readiness probe is not a receipt.
type PrivateReceipt struct {
	Service, Config    types.UID
	Digest             [32]byte
	Until              time.Time
	Processes, Proxies map[types.UID]string
}

// VerifyEndpoints re-reads both Services and requires all selected Pods to
// occur in both endpoint sets. Network and controller grants are separate.
func (p *PrivateCandidate) VerifyEndpoints(ctx context.Context, c client.Reader, receipt PrivateReceipt, now time.Time) error {
	return p.verifyEndpoints(ctx, c, receipt, now, nil)
}

func (p *PrivateCandidate) verifyEndpoints(ctx context.Context, c client.Reader, receipt PrivateReceipt, now time.Time, renewal func(*core.ConfigMap) bool) error {
	invalid := errors.New("stale private receiver evidence")
	if p == nil || p.Receiver == nil || len(p.Receiver.Service.Spec.Ports) != 1 || receipt.Service == "" || receipt.Config == "" || !now.Before(receipt.Until) || !now.Before(p.until) || len(receipt.Processes) == 0 || len(receipt.Proxies) != len(receipt.Processes) {
		return invalid
	}
	receiver := *p.Receiver
	if err := bindObserver(ctx, c, &receiver); err != nil {
		return err
	}
	want := &receiver.Service
	var cfg core.ConfigMap
	if err := c.Get(ctx, client.ObjectKeyFromObject(&p.Receiver.Config), &cfg); err != nil {
		return err
	}
	if cfg.UID != receipt.Config || cfg.DeletionTimestamp != nil || len(cfg.BinaryData) != 0 || sha256.Sum256([]byte(p.Receiver.Config.Data["listener.json"])) != receipt.Digest {
		return invalid
	}
	if renewal != nil {
		if !renewal(&cfg) {
			return invalid
		}
	} else if !maps.Equal(cfg.Data, p.Receiver.Config.Data) {
		return invalid
	}
	var sa core.ServiceAccount
	if err := c.Get(ctx, client.ObjectKey{Namespace: want.Namespace, Name: p.accountName}, &sa); err != nil {
		return err
	}
	if sa.UID != p.accountUID || sa.DeletionTimestamp != nil {
		return invalid
	}
	for _, dst := range []struct {
		name string
		uid  types.UID
		port int32
	}{{p.sourceName, p.source, p.sourcePort}, {want.Name, receipt.Service, want.Spec.Ports[0].Port}} {
		var svc core.Service
		if err := c.Get(ctx, client.ObjectKey{Namespace: want.Namespace, Name: dst.name}, &svc); err != nil {
			return err
		}
		if svc.UID != dst.uid || svc.DeletionTimestamp != nil || svc.Spec.Type != core.ServiceTypeClusterIP || svc.Spec.PublishNotReadyAddresses || !maps.Equal(svc.Spec.Selector, want.Spec.Selector) {
			return invalid
		}
		if dst.name == want.Name && (svc.Spec.ClusterIP == core.ClusterIPNone || len(svc.Spec.ExternalIPs) != 0 ||
			len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0] != want.Spec.Ports[0]) {
			return invalid
		}
		selected := map[types.UID]bool{}
		ready, err := meshedEndpoints(ctx, c, &svc, srr.UpstreamRef{Port: dst.port}, func(pod *core.Pod) error {
			if dst.name == want.Name {
				template := &core.PodTemplateSpec{ObjectMeta: pod.ObjectMeta, Spec: pod.Spec}
				// Re-injection must be a no-op for every live receiver.
				before := len(pod.Spec.InitContainers)
				template.Spec.InitContainers = pod.Spec.InitContainers[:before:before]
				template.Spec.Volumes = pod.Spec.Volumes[:len(pod.Spec.Volumes):len(pod.Spec.Volumes)]
				if err := receiver.Inject(template); err != nil || len(template.Spec.InitContainers) != before {
					return invalid
				}
			}
			// A Linkerd restart invalidates the observed transport even if
			// the Envoy process and Pod UID are unchanged.
			proxyID := receipt.Proxies[pod.UID]
			matches := func(s core.ContainerStatus) bool {
				return s.Name == "linkerd-proxy" && s.ContainerID == proxyID && s.Ready && s.State.Running != nil
			}
			if proxyID == "" || !slices.ContainsFunc(pod.Status.InitContainerStatuses, matches) {
				return invalid
			}
			id := receipt.Processes[pod.UID]
			if id == "" || pod.Spec.ServiceAccountName != p.accountName {
				return invalid
			}
			for _, s := range pod.Status.InitContainerStatuses {
				if s.Name == "olares-mesh-receiver" && s.ContainerID == id && s.State.Running != nil && s.Ready {
					selected[pod.UID] = false
					return nil
				}
			}
			return invalid
		}, func(pod *core.Pod, port int32) error {
			if !p.Receiver.MatchesPort(dst.name, port) {
				return invalid
			}
			selected[pod.UID] = true
			return nil
		})
		if err != nil {
			return err
		}
		if !ready || len(selected) != len(receipt.Processes) {
			return invalid
		}
		for _, seen := range selected {
			if !seen {
				return invalid
			}
		}
	}
	return nil
}

func (p entryPlan) sets() []entryPlan {
	out := []entryPlan{{business: p.business, auth: p.auth, policy: p.policy}}
	return append(out, p.extra...)
}

func viewerRouteNames(registry, viewer, owner string) (business, auth, policy string) {
	if viewer == owner {
		return registry, registry + "-l4-authz", registry + "-entry-auth"
	}
	return registry + "-v-" + viewer, registry + "-v-" + viewer + "-l4-authz", registry + "-v-" + viewer + "-entry-auth"
}

func compileViewerRoute(r *srr.SharedRouteRegistry, tenant string, hosts []string, businessName, authName, policyName string) entryPlan {
	hosts = slices.Clone(hosts)
	slices.Sort(hosts)
	route := func(name, section, path string, target map[string]any, filters ...any) *unstructured.Unstructured {
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(gatewayGVK.GroupVersion().WithKind("HTTPRoute"))
		o.SetName(name)
		o.SetNamespace(r.Namespace)
		setOwnerSRR(o, r)
		o.SetLabels(map[string]string{entryLabel: string(r.UID)})
		rule := map[string]any{"matches": []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": path}}}, "backendRefs": []any{target}}
		if section == businessSection {
			rule["timeouts"] = businessTimeouts()
		} else {
			rule["timeouts"] = map[string]any{"request": "15s", "backendRequest": "15s"}
		}
		if len(filters) > 0 {
			rule["filters"] = filters
		}
		parent := map[string]any{
			"group": gatewayGVK.Group, "kind": "Gateway", "name": defaultGatewayName,
			"namespace": defaultGatewayNS, "sectionName": section,
		}
		o.Object["spec"] = map[string]any{"parentRefs": []any{parent}, "rules": []any{rule}}
		_ = unstructured.SetNestedStringSlice(o.Object, hosts, "spec", "hostnames")
		return o
	}
	target := entryBackend(r.Namespace, r.Spec.Upstream.ServiceName, r.Spec.Upstream.Port)
	verifier := entryBackend(authNamespace, authBackend, 9091)
	rewrite := map[string]any{
		"type":       "URLRewrite",
		"urlRewrite": map[string]any{"path": map[string]any{"type": "ReplaceFullPath", "replaceFullPath": verifyPath + "/tenants/" + tenant}},
	}
	check := route(authName, authSection, verifyPath, verifier, rewrite)
	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(securityPolicyGVK)
	policy.SetName(policyName)
	policy.SetNamespace(r.Namespace)
	setOwnerSRR(policy, r)
	policy.SetLabels(map[string]string{entryLabel: string(r.UID)})
	policy.Object["spec"] = map[string]any{
		"targetRef": map[string]any{"group": gatewayGVK.Group, "kind": "HTTPRoute", "name": businessName},
		"extAuth": map[string]any{
			"failOpen":         false,
			"headersToExtAuth": []any{"authorization", "cookie", "x-forwarded-for", "x-authorization", "accept", "x-original-url", "x-original-method"},
			"http": map[string]any{
				"pathOverride":     receiverVerifyPath(tenant, r),
				"backendRefs":      []any{entryBackend(authNamespace, authBackend, 9091)},
				"headersToBackend": verifiedHeaders("", false),
			},
		},
	}
	return entryPlan{business: route(businessName, businessSection, "/", target), auth: check, policy: policy}
}

func compileViewerSets(r *srr.SharedRouteRegistry, b EntryBinding, routes []gateway.ViewerRoute, private *privateTarget) (entryPlan, error) {
	owner := r.Annotations["gateway.olares.io/extauth-user"]
	var plan entryPlan
	// The owner can occur anywhere in the sorted viewer list.
	var extra []entryPlan
	for _, route := range routes {
		if len(route.Hosts) == 0 {
			continue
		}
		v := route.Viewer
		if v.Name == owner && b.OwnerUID != "" && v.UID != b.OwnerUID {
			return entryPlan{}, fmt.Errorf("stale viewer owner")
		}
		business, auth, policy := viewerRouteNames(r.Name, v.Name, owner)
		// Reserve the auth route suffix independent of which other viewers exist.
		if v.Name != owner && strings.HasSuffix(v.Name, "-l4-authz") {
			digest := sha256.Sum256([]byte(string(r.UID) + "\x00" + string(v.UID)))
			business = fmt.Sprintf("viewer-%x", digest[:16])
			auth, policy = business+"-l4-authz", business+"-entry-auth"
		}
		compiled := compileViewerRoute(r, route.Viewer.Name, route.Hosts, business, auth, policy)
		if private != nil {
			if err := private.bind(&compiled, r, v); err != nil {
				return entryPlan{}, err
			}
		}
		if route.Viewer.Name == owner {
			plan = compiled
			continue
		}
		extra = append(extra, compiled)
	}
	if plan.business == nil {
		return entryPlan{}, fmt.Errorf("missing application owner viewer")
	}
	plan.extra = extra
	return plan, nil
}

func desiredEntryNames(p entryPlan) map[string]struct{} {
	names := map[string]struct{}{}
	for _, set := range p.sets() {
		for _, o := range []*unstructured.Unstructured{set.business, set.auth, set.policy} {
			if o != nil {
				names[o.GetKind()+"/"+o.GetName()] = struct{}{}
			}
		}
	}
	return names
}
func meshedEndpoints(ctx context.Context, c client.Reader, svc *core.Service, upstream srr.UpstreamRef, verify func(*core.Pod) error, onPort func(*core.Pod, int32) error) (bool, error) {
	var pods core.PodList
	if err := c.List(ctx, &pods, client.InNamespace(svc.Namespace), client.MatchingLabels(svc.Spec.Selector)); err != nil {
		return false, err
	}
	if pods.Continue != "" || len(pods.Items) == 0 {
		return false, nil
	}
	byID := map[types.UID]*core.Pod{}
	for i := range pods.Items {
		p := &pods.Items[i]
		if !access.ReadySharedProxy(p, 0) {
			return false, nil
		}
		if verify != nil {
			if err := verify(p); err != nil {
				return false, err
			}
		}
		byID[p.UID] = p
	}
	var slices discovery.EndpointSliceList
	if err := c.List(ctx, &slices, client.InNamespace(svc.Namespace), client.MatchingLabels{discovery.LabelServiceName: svc.Name}); err != nil {
		return false, err
	}
	if slices.Continue != "" {
		return false, nil
	}
	ready := false
	for i := range slices.Items {
		s := &slices.Items[i]
		if !meta.IsControlledBy(s, svc) || s.DeletionTimestamp != nil {
			return false, nil
		}
		port, target := sharedEndpointPort(svc, upstream, s)
		if port < 1 && len(s.Endpoints) > 0 {
			return false, nil
		}
		for _, ep := range s.Endpoints {
			ref := ep.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.Namespace != svc.Namespace || len(ep.Addresses) == 0 {
				return false, nil
			}
			p := byID[ref.UID]
			if p == nil || p.Name != ref.Name {
				return false, nil
			}
			if target.Type == intstr.String {
				actual, err := access.ContainerPort(p.Spec.Containers, target)
				if err != nil || actual != port {
					return false, nil
				}
			}
			if !access.ReadySharedProxy(p, port) {
				return false, nil
			}
			if onPort != nil {
				if err := onPort(p, port); err != nil {
					return false, err
				}
			}
			for _, addr := range ep.Addresses {
				match := addr != "" && p.Status.PodIP == addr
				for _, ip := range p.Status.PodIPs {
					match = match || addr != "" && ip.IP == addr
				}
				if !match {
					return false, nil
				}
			}
			if ep.Conditions.Ready == nil || !*ep.Conditions.Ready || ep.Conditions.Terminating != nil && *ep.Conditions.Terminating {
				return false, nil
			}
			ready = true
		}
	}
	return ready, nil
}

// EndpointSlice names refer to Service ports. The intercepted port can
// differ from the Service port and can vary between named-port replicas.
func sharedEndpointPort(svc *core.Service, upstream srr.UpstreamRef, slice *discovery.EndpointSlice) (int32, intstr.IntOrString) {
	for _, sp := range svc.Spec.Ports {
		if sp.Protocol != core.ProtocolTCP || (upstream.Port > 0 && sp.Port != upstream.Port) ||
			(upstream.Port == 0 && (upstream.PortName == "" || sp.Name != upstream.PortName)) {
			continue
		}
		var port int32
		for _, ep := range slice.Ports {
			name := ""
			if ep.Name != nil {
				name = *ep.Name
			}
			if name != sp.Name || ep.Protocol != nil && *ep.Protocol != core.ProtocolTCP {
				continue
			}
			if port != 0 || ep.Port == nil || *ep.Port < 1 || *ep.Port > 65535 {
				return -1, intstr.IntOrString{}
			}
			port = *ep.Port
		}
		if port > 0 && (sp.TargetPort.IntVal == 0 || sp.TargetPort.IntVal == port) {
			return port, sp.TargetPort
		}
	}
	return -1, intstr.IntOrString{}
}
