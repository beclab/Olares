package network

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
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/telemetry"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const EntrancesKey = access.Group + "/entry-listeners"
const entrancePrefix = "route-agw-"

var errEntrancePending = errors.New("entrance enrollment pending")
var errPartialEntrance = errors.New("partial entrance inventory")

// Admission derives this from verified Pods and EndpointSlices, never from a
// request header, an application annotation or an unverified route.
type Entrance struct {
	Namespace              string
	NamespaceUID, Workload types.UID
	Selector               map[string]string
	Port                   int32
	Owner                  string   `json:",omitempty"`
	Probes                 []string `json:",omitempty"`
	Proof                  string
}

func (l Entrance) name() string {
	// A release upgrade can replace the workload UID. Linkerd allows only
	// one Server per selected Pod port, including across Service aliases.
	return entrancePrefix + digest([]any{l.Selector, l.Port})[:24]
}

type fields = map[string]any

const (
	serverKind = iota
	meshAuthn
	networkAuthn
	httpRoute
	authz
	legacyAuthz
	grpcRoute
)

var entranceResources = []schema.GroupVersionResource{
	{Group: wizardGroup, Version: "v1beta3", Resource: "servers"},
	{Group: wizardGroup, Version: "v1alpha1", Resource: "meshtlsauthentications"},
	{Group: wizardGroup, Version: "v1alpha1", Resource: "networkauthentications"},
	{Group: wizardGateway, Version: "v1", Resource: "httproutes"},
	{Group: wizardGroup, Version: "v1alpha1", Resource: "authorizationpolicies"},
	{Group: wizardGroup, Version: "v1beta1", Resource: "serverauthorizations"},
	{Group: wizardGateway, Version: "v1", Resource: "grpcroutes"},
}

// Policies renders the complete receiver-side contract for an entrance.
func (l Entrance) Policies(pin types.UID, nodes []string) []*unstructured.Unstructured {
	name := l.name()
	var result []*unstructured.Unstructured
	add := func(index int, kind, name string, spec fields) {
		gvr := entranceResources[index]
		obj := &unstructured.Unstructured{Object: fields{"apiVersion": gvr.GroupVersion().String(), "kind": kind, "spec": spec}}
		obj.SetName(name)
		obj.SetNamespace(l.Namespace)
		obj.SetLabels(map[string]string{ManagedBy: Executor, ScopeLabel: string(l.NamespaceUID)})
		obj.SetAnnotations(map[string]string{InstallationKey: string(pin)})
		result = append(result, obj)
	}
	ref := func(group, kind, key string) fields { return fields{"group": group, "kind": kind, "name": key} }
	server := ref(wizardGroup, "Server", name)
	selector := fields{}
	for k, v := range l.Selector {
		selector[k] = v
	}
	selector["linkerd.io/control-plane-ns"] = "os-mesh"
	add(serverKind, "Server", name, fields{"port": int64(l.Port), "podSelector": fields{"matchLabels": selector}, "accessPolicy": "deny", "proxyProtocol": "unknown"})
	add(meshAuthn, "MeshTLSAuthentication", name, fields{"identityRefs": []any{fields{"kind": "ServiceAccount", "namespace": "os-gateway", "name": "app-gateway-proxy"}}})
	// On a private Shared entrance require the session headers returned by
	// Auth after AGW has removed inbound identity headers. A server-wide
	// grant would also authorize anonymous requests on the same port.
	target := server
	var headers []any
	if l.Owner != "" {
		target = ref(wizardGateway, "HTTPRoute", name)
		for _, h := range []string{"x-bfl-user", "remote-user"} {
			headers = append(headers, fields{"name": h, "type": "Exact", "value": l.Owner})
		}
	}
	add(authz, "AuthorizationPolicy", name, fields{"targetRef": target, "requiredAuthenticationRefs": []any{ref(wizardGroup, "MeshTLSAuthentication", name)}})
	// Explicit routes suppress Linkerd's default probe exception (including
	// GET / on applications with a root probe). Only kubelet addresses may
	// use the exact probe paths without the gateway's mTLS identity.
	route := func(key string, matches []any) {
		add(httpRoute, "HTTPRoute", key, fields{"parentRefs": []any{server}, "rules": []any{fields{"matches": matches}}})
	}
	root := fields{"path": fields{"type": "PathPrefix", "value": "/"}}
	matches := []any{root}
	if l.Owner != "" {
		root["headers"] = headers
		// Exact GET probes take precedence over prefixes. Keep authenticated
		// requests to those paths (including GET /) on the owner route.
		for _, path := range l.Probes {
			matches = append(matches, fields{"method": "GET", "path": fields{"type": "Exact", "value": path}, "headers": headers})
		}
	}
	route(name, matches)
	if len(l.Probes) > 0 {
		key := name + "-probe"
		var nets, matches []any
		for _, node := range nodes {
			nets = append(nets, fields{"cidr": node})
		}
		for _, path := range l.Probes {
			matches = append(matches, fields{"method": "GET", "path": fields{"type": "Exact", "value": path}})
		}
		route(key, matches)
		add(networkAuthn, "NetworkAuthentication", key, fields{"networks": nets})
		add(authz, "AuthorizationPolicy", key, fields{"targetRef": ref(wizardGateway, "HTTPRoute", key), "requiredAuthenticationRefs": []any{ref(wizardGroup, "NetworkAuthentication", key)}})
	}
	return result
}

func ownedEntrance(o *unstructured.Unstructured, ns string, uid, pin types.UID) bool {
	return o.GetNamespace() == ns && o.GetUID() != "" && o.GetResourceVersion() != "" && o.GetDeletionTimestamp() == nil &&
		len(o.GetOwnerReferences())+len(o.GetFinalizers()) == 0 && o.GetLabels()[ManagedBy] == Executor &&
		o.GetLabels()[ScopeLabel] == string(uid) && o.GetAnnotations()[InstallationKey] == string(pin)
}

// Ready is checked by the route writer on every publication, even
// for an existing Ready route. A handoff alone is not a data plane grant.
func (l Entrance) Ready(ctx context.Context, c client.Reader, pin types.UID) error {
	for _, o := range l.Policies(pin, nil) {
		// The network executor validates the live node list. The route
		// writer has no read permission on NetworkAuthentication.
		if o.GetKind() == "NetworkAuthentication" {
			continue
		}
		live := new(unstructured.Unstructured)
		live.SetGroupVersionKind(o.GroupVersionKind())
		if err := c.Get(ctx, client.ObjectKeyFromObject(o), live); err != nil {
			return err
		}
		if !ownedEntrance(live, l.Namespace, l.NamespaceUID, pin) || !reflect.DeepEqual(live.Object["spec"], o.Object["spec"]) ||
			(o.GetKind() == "HTTPRoute" && !acceptedMeshRoute(live, l.name())) {
			return fmt.Errorf("unverified entrance %s", o.GetKind())
		}
	}
	return nil
}

func (e *executor) entranceCatalog(ctx context.Context, spaces []core.Namespace) (map[string]map[string]Entrance, error) {
	var control *core.Namespace
	for i := range spaces {
		if spaces[i].Name == ControlNamespace {
			control = &spaces[i]
			break
		}
	}
	if control == nil {
		var err error
		control, err = e.kube.CoreV1().Namespaces().Get(ctx, ControlNamespace, meta.GetOptions{})
		if err != nil {
			return nil, err
		}
	}
	scope, _, err := access.Scope(control, e.Installation)
	if err != nil {
		return nil, err
	}
	var all map[string]Entrance
	if raw := control.Annotations[EntrancesKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &all); err != nil {
			return nil, err
		}
	}
	out := map[string]map[string]Entrance{}
	for ns, f := range scope {
		if f.Mesh && !isInfrastructure(ns) && access.ApplicationNamespace(ns) {
			out[ns] = map[string]Entrance{}
		}
	}
	for uid, l := range all {
		if out[l.Namespace] == nil || scope[l.Namespace].UID != l.NamespaceUID || uid == "" || l.Workload == "" ||
			len(l.Selector) == 0 || l.Port < 1 || l.Port > 65535 || l.Proof == "" {
			return nil, fmt.Errorf("invalid entrance handoff")
		}
		out[l.Namespace][uid] = l
	}
	return out, nil
}

// Verify the admission guard and the live gateway before a receiver grant.
// Use one validation per inventory pass, not one per Pod or listener.
func (e *executor) validateEntrances(ctx context.Context, catalog map[string]map[string]Entrance) error {
	if len(catalog) == 0 {
		return nil
	}
	a, err := (access.Registry{Client: e.kube}).Guarded(ctx, e.Installation)
	if err != nil {
		return err
	}
	gateway, err := e.kube.CoreV1().Namespaces().Get(ctx, "os-gateway", meta.GetOptions{})
	if err != nil {
		return err
	}
	if a.Writers[access.Executor] != e.Account || gateway.UID == "" || a.Fences["os-gateway"].UID != gateway.UID {
		return fmt.Errorf("unbound entrance executor or gateway")
	}
	for ns, ls := range catalog {
		f := a.Fences[ns]
		if !f.Mesh || f.UID == "" {
			return fmt.Errorf("unprotected entrance namespace %s", ns)
		}
		for _, l := range ls {
			if l.NamespaceUID != f.UID {
				return fmt.Errorf("replaced entrance namespace %s", ns)
			}
		}
	}
	_, err = access.GatewayDigest(ctx, e.reader)
	return err
}

// A second authorization is additive in Linkerd. Gateway API routes with
// Gateway parents are independent of the receiver-side Server.
func conflictsWithEntrance(i int, o *unstructured.Unstructured) bool {
	switch i {
	case legacyAuthz, authz, serverKind:
		return true
	case grpcRoute, httpRoute:
		parents, _, _ := unstructured.NestedSlice(o.Object, "spec", "parentRefs")
		for _, raw := range parents {
			parent, _ := raw.(fields)
			if parent["group"] == wizardGroup && parent["kind"] == "Server" {
				return true
			}
		}
	}
	return false
}

func (e *executor) reconcileEntrances(ctx context.Context, ns *core.Namespace, listeners map[string]Entrance, routes map[string]string, nodes []string) (bool, error) {
	want := map[string]*unstructured.Unstructured{}
	complete := true
	for uid, proof := range routes {
		l, ok := listeners[uid]
		if !ok || l.NamespaceUID != ns.UID || l.Namespace != ns.Name || proof == "" || l.Proof != proof {
			complete = false
			continue
		}
		if len(l.Probes) > 0 && len(nodes) == 0 {
			return false, fmt.Errorf("no kubelet addresses")
		}
		for _, o := range l.Policies(e.Installation, nodes) {
			key := o.GetKind() + "/" + o.GetName()
			if old := want[key]; old != nil && !reflect.DeepEqual(old.Object["spec"], o.Object["spec"]) {
				return false, fmt.Errorf("conflicting entrance aliases")
			}
			want[key] = o
		}
	}
	live := map[string]*unstructured.Unstructured{}
	kinds := []string{"Server", "MeshTLSAuthentication", "NetworkAuthentication", "HTTPRoute", "AuthorizationPolicy"}
	for i, gvr := range entranceResources {
		list, err := e.mesh.Resource(gvr).Namespace(ns.Name).List(ctx, meta.ListOptions{})
		if err != nil {
			return false, err
		}
		if list.GetContinue() != "" || list.GetResourceVersion() == "" {
			return false, errPartialEntrance
		}
		for j := range list.Items {
			o := &list.Items[j]
			if i >= len(kinds) || !strings.HasPrefix(o.GetName(), entrancePrefix) {
				if conflictsWithEntrance(i, o) {
					return false, fmt.Errorf("unmanaged receiver policy %s/%s", o.GetKind(), o.GetName())
				}
				continue
			}
			if !ownedEntrance(o, ns.Name, ns.UID, e.Installation) || o.GetKind() != kinds[i] || o.GetAPIVersion() != gvr.GroupVersion().String() {
				return false, fmt.Errorf("foreign entrance %s/%s", o.GetKind(), o.GetName())
			}
			live[o.GetKind()+"/"+o.GetName()] = o
		}
	}
	// Recheck namespace identity after listing. Withdraw obsolete grants
	// first. Never restore a permissive proxy default on route loss.
	if err := (&Plan{namespace: ns}).check(ctx, e.kube); err != nil {
		return false, err
	}
	for _, i := range []int{authz, httpRoute, networkAuthn, meshAuthn} {
		for key, o := range live {
			if o.GetKind() != kinds[i] || want[key] != nil {
				continue
			}
			// Preserve the explicit deny route. When endpoints temporarily
			// lose readiness, keep kubelet probes working for recovery.
			isProbe := strings.HasSuffix(o.GetName(), "-probe")
			if (i == httpRoute && !isProbe) || (!complete && isProbe) {
				continue
			}
			uid, rv := o.GetUID(), o.GetResourceVersion()
			return false, telemetry.Write(o.GetKind(), "delete", e.mesh.Resource(entranceResources[i]).Namespace(ns.Name).Delete(ctx, o.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}))
		}
	}
	keys := slices.Sorted(maps.Keys(want))
	changed := false
	// Stage the probe path and dependencies before enabling the Server.
	for _, i := range []int{meshAuthn, networkAuthn, httpRoute, authz, serverKind} {
		kind := kinds[i]
		api := e.mesh.Resource(entranceResources[i]).Namespace(ns.Name)
		for _, key := range keys {
			o := want[key]
			if o.GetKind() != kind {
				continue
			}
			old := live[key]
			if old != nil && reflect.DeepEqual(old.Object["spec"], o.Object["spec"]) {
				if kind == "HTTPRoute" && !acceptedMeshRoute(old, strings.TrimSuffix(o.GetName(), "-probe")) {
					complete = false
				}
				continue
			}
			var err error
			if old == nil {
				_, err = api.Create(ctx, o, meta.CreateOptions{FieldValidation: meta.FieldValidationStrict})
				telemetry.Write(o.GetKind(), "create", err)
			} else {
				old.Object["spec"] = o.Object["spec"]
				_, err = api.Update(ctx, old, meta.UpdateOptions{FieldValidation: meta.FieldValidationStrict})
				telemetry.Write(o.GetKind(), "update", err)
			}
			if err != nil {
				return false, err
			}
			changed = true
		}
	}
	if changed {
		return false, nil
	}
	if !complete {
		return false, errEntrancePending
	}
	return true, nil
}

// Restrict transport while enrollment or repair is pending. A second
// additive NetworkPolicy cannot narrow an existing mesh-wide allow.
func restrictEntrance(p *net.NetworkPolicy) {
	p.Spec.Ingress[0].From[0].NamespaceSelector = &meta.LabelSelector{MatchLabels: map[string]string{core.LabelMetadataName: "os-gateway"}}
	p.Spec.Ingress[0].From[0].PodSelector.MatchLabels["gateway.envoyproxy.io/owning-gateway-name"] = "app-gateway"
}

func RestrictedEntrance(p *net.NetworkPolicy, expected net.NetworkPolicySpec) bool {
	if !access.ApplicationNamespace(p.Namespace) || p.Name != "mesh-inbound" || len(expected.Ingress) != 1 || len(expected.Ingress[0].From) != 1 {
		return false
	}
	if selector := expected.Ingress[0].From[0].PodSelector; selector == nil || selector.MatchLabels == nil {
		return false
	}
	reduced := &net.NetworkPolicy{Spec: *expected.DeepCopy()}
	restrictEntrance(reduced)
	return equality.Semantic.DeepEqual(p.Spec, reduced.Spec)
}
