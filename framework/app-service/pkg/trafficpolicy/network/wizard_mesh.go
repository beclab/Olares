package network

import (
	"context"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const wizardPin = "access.olares.io/wizard-entry"
const wizardGroup = "policy.linkerd.io"
const wizardGateway = "gateway.networking.k8s.io"

type wizardResource struct {
	gvr schema.GroupVersionResource
	obj *unstructured.Unstructured
}

func wizardObjects(namespace, owner string, uid types.UID, sources []net.NetworkPolicyPeer) []wizardResource {
	type obj = map[string]any
	var resources []wizardResource
	add := func(group, version, kind, plural, name string, spec obj) {
		u := &unstructured.Unstructured{Object: obj{"apiVersion": group + "/" + version, "kind": kind, "spec": spec}}
		u.SetName(name)
		u.SetNamespace(namespace)
		u.SetLabels(map[string]string{ManagedBy: Executor})
		u.SetOwnerReferences([]meta.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "wizard", UID: uid}})
		resources = append(resources, wizardResource{schema.GroupVersionResource{Group: group, Version: version, Resource: plural}, u})
	}
	ref := func(group, kind, name string) obj { return obj{"group": group, "kind": kind, "name": name} }
	route := func(name string, nets, rules []any) {
		add(wizardGroup, "v1alpha1", "NetworkAuthentication", "networkauthentications", name, obj{"networks": nets})
		add(wizardGateway, "v1", "HTTPRoute", "httproutes", name, obj{
			"parentRefs": []any{ref(wizardGroup, "Server", wizardPolicy)}, "rules": rules})
		add(wizardGroup, "v1alpha1", "AuthorizationPolicy", "authorizationpolicies", name, obj{
			"targetRef": ref(wizardGateway, "HTTPRoute", name), "requiredAuthenticationRefs": []any{ref(wizardGroup, "NetworkAuthentication", name)}})
	}
	rule := func(method, kind string, paths ...string) obj {
		matches := []any{}
		for _, path := range paths {
			matches = append(matches, obj{"method": method, "path": obj{"type": kind, "value": path}})
		}
		return obj{"matches": matches}
	}
	// Use the same source ranges for the page, assets and activation APIs.
	nets := make([]any, 0, len(sources))
	for _, peer := range sources {
		network := obj{"cidr": peer.IPBlock.CIDR}
		if len(peer.IPBlock.Except) > 0 {
			except := make([]any, len(peer.IPBlock.Except))
			for i, cidr := range peer.IPBlock.Except {
				except[i] = cidr
			}
			network["except"] = except
		}
		nets = append(nets, network)
	}
	route("wizard-entry-index", nets, []any{rule("GET", "Exact", "/"), rule("HEAD", "Exact", "/")})
	const assets = "^/((js|css|img|icons|fonts|auth/icons)/([a-zA-Z0-9_@-]+/)*[a-zA-Z0-9_@-][a-zA-Z0-9_.@-]*[.](js|css|png|jpg|jpeg|svg|webp|ico|woff2?|ttf|wasm)|[a-f0-9]{32}[.]js)$"
	reads := []string{"/bfl/info/v1/olares-info", "/bfl/backend/v1/ip", "/bfl/settings/v1alpha1/ssl/task-state"}
	posts := []string{"/bfl/settings/v1alpha1/activate", "/api/firstfactor", "/api/secondfactor/totp", "/api/refresh", "/server", "/server/"}
	password := "/bfl/iam/v1alpha1/users/" + owner + "/password"
	route(wizardPolicy, nets, []any{
		rule("GET", "Exact", "/index.html", "/favicon.ico"), rule("GET", "RegularExpression", assets), rule("HEAD", "RegularExpression", assets),
		rule("GET", "Exact", reads...), rule("POST", "Exact", posts...), rule("PUT", "Exact", password),
		rule("OPTIONS", "Exact", append(reads, password)...), rule("OPTIONS", "Exact", "/bfl/settings/v1alpha1/activate", "/server", "/server/"),
	})
	// Install the deny-by-default Server last to preserve probe availability.
	add(wizardGroup, "v1beta3", "Server", "servers", wizardPolicy, obj{"port": int64(80), "proxyProtocol": "HTTP/1", "accessPolicy": "deny", "podSelector": obj{"matchLabels": obj{"app": "wizard", "linkerd.io/control-plane-ns": "os-mesh"}}})
	return resources
}

// Only refresh source networks for the same verified Wizard deployment.
// Withdraw the old NetworkPolicy before changing Linkerd authentication.
func ensureWizard(ctx context.Context, mesh dynamic.Interface, objects []wizardResource, open bool) (bool, error) {
	accepted := true
	for _, item := range objects {
		want := item.obj
		api := mesh.Resource(item.gvr).Namespace(want.GetNamespace())
		live, err := api.Get(ctx, want.GetName(), meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			if open {
				return false, nil
			}
			live, err = api.Create(ctx, want, meta.CreateOptions{})
		}
		if err != nil {
			return false, err
		}
		if live.GetDeletionTimestamp() != nil || live.GetLabels()[ManagedBy] != Executor || !reflect.DeepEqual(live.GetOwnerReferences(), want.GetOwnerReferences()) {
			return false, fmt.Errorf("wizard entry conflict: %s/%s", want.GetKind(), want.GetName())
		}
		if !reflect.DeepEqual(live.Object["spec"], want.Object["spec"]) {
			if want.GetKind() != "NetworkAuthentication" {
				return false, fmt.Errorf("wizard entry conflict: %s/%s", want.GetKind(), want.GetName())
			}
			if open {
				return false, nil
			}
			live.Object["spec"] = want.Object["spec"]
			if _, err = api.Update(ctx, live, meta.UpdateOptions{}); err != nil {
				return false, err
			}
			accepted = false
		}
		if want.GetKind() == "HTTPRoute" && !wizardAccepted(live) {
			accepted = false
		}
	}
	return accepted, nil
}

func wizardAccepted(route *unstructured.Unstructured) bool {
	return acceptedMeshRoute(route, wizardPolicy)
}

func acceptedMeshRoute(route *unstructured.Unstructured, name string) bool {
	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	for _, v := range parents {
		p, _ := v.(map[string]any)
		parent, _, _ := unstructured.NestedMap(p, "parentRef")
		if p["controllerName"] != "linkerd.io/policy-controller" || parent["name"] != name || parent["group"] != wizardGroup || parent["kind"] != "Server" || (parent["namespace"] != nil && parent["namespace"] != route.GetNamespace()) {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(p, "conditions")
		for _, raw := range conditions {
			c, _ := raw.(map[string]any)
			if c["type"] == "Accepted" && c["status"] == "True" && route.GetGeneration() > 0 && c["observedGeneration"] == route.GetGeneration() {
				return true
			}
		}
	}
	return false
}

func wizardRelease(o meta.Object, ns string) bool {
	return o.GetUID() != "" && o.GetDeletionTimestamp() == nil && o.GetNamespace() == ns && o.GetAnnotations()["meta.helm.sh/release-name"] == "wizard" && o.GetAnnotations()["meta.helm.sh/release-namespace"] == ns && o.GetLabels()[ManagedBy] == "Helm"
}

func wizardListener(svc *core.Service) bool {
	return len(svc.Spec.Ports) == 1 && svc.Spec.Ports[0].Protocol == core.ProtocolTCP &&
		svc.Spec.Ports[0].Port == 80 && svc.Spec.Ports[0].TargetPort == intstr.FromInt32(80) &&
		!svc.Spec.PublishNotReadyAddresses && len(svc.Spec.ExternalIPs) == 0 &&
		maps.Equal(svc.Spec.Selector, map[string]string{"app": "wizard"})
}

// SyncWizard keeps the NodePort rule closed until the installer has pinned every
// endpoint identity and both routes have been accepted for this generation.
func SyncWizard(ctx context.Context, k kubernetes.Interface, d dynamic.Interface, in Inputs, installation, owner types.UID, open bool) (bool, error) {
	if in.Nodes == nil || in.Wizard == nil || in.Target.Namespace == nil || in.Target.UID == "" || in.Target.Owner == "" || installation == "" || owner == "" {
		return false, fmt.Errorf("incomplete wizard enrollment")
	}
	ns := in.Target.Namespace.Name
	if ns != "user-space-"+in.Target.Owner {
		return false, fmt.Errorf("invalid wizard namespace")
	}
	sources, err := wizardSources(in)
	if err != nil {
		return false, err
	}
	get := meta.GetOptions{}
	svc, err := k.CoreV1().Services(ns).Get(ctx, "wizard", get)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	dep, err := k.AppsV1().Deployments(ns).Get(ctx, "wizard", get)
	if err != nil {
		return false, err
	}
	sa, err := k.CoreV1().ServiceAccounts(ns).Get(ctx, "bfl-wizard", get)
	if err != nil {
		return false, err
	}
	for _, o := range []meta.Object{svc, dep, sa} {
		if !wizardRelease(o, ns) {
			return false, fmt.Errorf("unverified wizard identity")
		}
	}
	want := strings.Join([]string{string(installation), string(in.Target.UID), string(owner), string(svc.UID), string(dep.UID), string(sa.UID), in.Wizard.Pin}, "/")
	tpl := dep.Spec.Template
	if svc.Spec.Type != core.ServiceTypeNodePort || !wizardListener(svc) || svc.Spec.Ports[0].NodePort != 30180 ||
		tpl.Spec.ServiceAccountName != sa.Name || tpl.Labels["app"] != "wizard" || tpl.Annotations["linkerd.io/inject"] != "enabled" || tpl.Annotations["config.linkerd.io/default-inbound-policy"] != "cluster-authenticated" {
		return false, fmt.Errorf("changed wizard listener")
	}
	// Bind once. A retry may refresh only the IP of the same node.
	if prior := svc.Annotations[wizardPin]; prior != "" && prior != want {
		old, raw, ok := strings.Cut(prior, "@")
		prefix, _, _ := strings.Cut(want, "@")
		if _, err := netip.ParsePrefix(raw); !ok || err != nil || old != prefix {
			return false, fmt.Errorf("changed wizard registration")
		}
	}
	if svc.Annotations[wizardPin] != want || svc.Spec.ExternalTrafficPolicy != core.ServiceExternalTrafficPolicyCluster {
		svc.Annotations[wizardPin] = want
		svc.Spec.ExternalTrafficPolicy = core.ServiceExternalTrafficPolicyCluster
		_, err = k.CoreV1().Services(ns).Update(ctx, svc, meta.UpdateOptions{})
		return false, err
	}
	ready, err := ensureWizard(ctx, d, wizardObjects(ns, in.Target.Owner, dep.UID, sources), open)
	if !ready || err != nil {
		return false, err
	}
	// A ready route alone does not prove which Pod receives the NodePort.
	receiver := access.Receiver{
		Instance: access.Instance{Namespace: ns, NamespaceUID: in.Target.UID, Owner: in.Target.Owner, NamespaceType: "UserSpace",
			Application: "wizard", Account: sa.Name, AccountUID: sa.UID, InstallationUID: dep.UID, WorkloadUID: dep.UID},
		Service: svc.Name, ServiceUID: svc.UID, Port: 80, PortName: svc.Spec.Ports[0].Name, TargetPort: 80, Selector: svc.Spec.Selector,
	}
	live, ok, err := receiver.Observe(ctx, k, nil)
	return ok && live.Service.ResourceVersion == svc.ResourceVersion && receiver.WizardReady(live), err
}
