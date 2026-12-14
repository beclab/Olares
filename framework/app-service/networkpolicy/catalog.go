// Package networkpolicy compiles Olares transport rules independently of the installer.
package networkpolicy

import (
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/yaml"
)

const Owner = "olares-traffic-policy-controller"

// PolicyClassLabel identifies the source of the ingress decision for operators.
const PolicyClassLabel = "traffic.olares.io/policy-class"
const OwnerLabel = "app.kubernetes.io/managed-by"
const Prefix = "transport-"

const GPUNamespace = "os-gpu"

const NamespaceDenyIngress = "olares-namespace-default-deny-ingress"

var compiledIngress = rules.Derived(loadCatalog)

func protectedPeers(calls []rules.HTTPCall) []netv1.NetworkPolicyPeer {
	var peers []netv1.NetworkPolicyPeer
	for _, c := range calls {
		ns, _, _ := strings.Cut(c.Caller, "/")
		selector := maps.Clone(c.Selector)
		selector["linkerd.io/control-plane-ns"] = "os-mesh"
		if !slices.ContainsFunc(peers, func(peer netv1.NetworkPolicyPeer) bool {
			return peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] == ns && maps.Equal(peer.PodSelector.MatchLabels, selector)
		}) {
			peers = append(peers, namespacedPeer(ns, selector))
		}
	}
	return peers
}

// Verify that the observed transport admits the enrolled gateway to Auth's mesh port.
func GatewayVerifyTransportReady(p *netv1.NetworkPolicy) bool {
	if p.DeletionTimestamp != nil || p.Namespace != frameworkmesh.Namespace || p.Name != Prefix+"auth-backend-http-mesh" ||
		p.Labels[OwnerLabel] != Owner || !reflect.DeepEqual(p.Spec.PodSelector, meta.LabelSelector{MatchLabels: rules.WorkloadSelector("os-framework.authelia-backend-strict")}) {
		return false
	}
	peer := namespacedPeer("os-gateway", meshedSelector(rules.WorkloadSelector("os-gateway.app-gateway")))
	for _, rule := range p.Spec.Ingress {
		if reflect.DeepEqual(rule.Ports, []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}) && slices.ContainsFunc(rule.From, func(v netv1.NetworkPolicyPeer) bool { return reflect.DeepEqual(peer, v) }) {
			return true
		}
	}
	return false
}

func loadCatalog() map[string][]netv1.NetworkPolicy {
	catalog := map[string][]netv1.NetworkPolicy{}
	for _, key := range rules.IngressNames() {
		d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(rules.IngressManifest(key)), 4096)
		for {
			var p netv1.NetworkPolicy
			if err := d.Decode(&p); err == io.EOF {
				break
			} else if err != nil {
				panic(fmt.Errorf("%s: %w", key, err))
			}
			if p.Kind != "NetworkPolicy" || p.Name == "" || p.Namespace == "" {
				panic("invalid NetworkPolicy in " + key)
			}
			if p.Labels == nil {
				p.Labels = map[string]string{}
			}
			p.Labels[OwnerLabel] = Owner
			if key == "tapr-http" {
				p.Spec.PodSelector.MatchLabels = rules.Receiver(key).Selector
			}
			catalog[key] = append(catalog[key], p)
		}
	}
	return catalog
}

// ProtectedIngress combines callers sharing a receiver. Removing one path must
// retain transport for another authorized path from the same workload.
func ProtectedIngress(parent, namespace string, calls []rules.HTTPCall) *netv1.NetworkPolicy {
	peers := protectedPeers(calls)
	if len(peers) == 0 {
		return nil
	}
	p := tenantIngress("http-"+parent, namespace, rules.Receiver(parent).Selector, netv1.NetworkPolicyIngressRule{From: peers, Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}})
	return &p
}

func Static(namespace string) []netv1.NetworkPolicy {
	var out []netv1.NetworkPolicy
	for _, key := range rules.StaticIngress() {
		for _, p := range compiledIngress()[key] {
			if p.Namespace == namespace {
				out = append(out, *p.DeepCopy())
			}
		}
	}
	return out
}

const TenantProxyAnnotation = "traffic.olares.io/tenant-proxy"

// WithdrawTenantProxy removes the retired workload from an existing policy
// definition without converting a last removed peer into an unrestricted rule.
func WithdrawTenantProxy(p *netv1.NetworkPolicy) {
	if p.Spec.PodSelector.MatchLabels["app"] == "systemserver" {
		p.Spec.Ingress = nil
		p.Spec.Egress = nil
		return
	}
	retired := func(peer netv1.NetworkPolicyPeer) bool {
		return peer.PodSelector != nil && peer.PodSelector.MatchLabels["app"] == "systemserver"
	}
	ingress := p.Spec.Ingress[:0]
	for _, rule := range p.Spec.Ingress {
		before := len(rule.From)
		rule.From = slices.DeleteFunc(rule.From, retired)
		if before == 0 || len(rule.From) > 0 {
			ingress = append(ingress, rule)
		}
	}
	if len(ingress) == 0 {
		ingress = nil
	}
	p.Spec.Ingress = ingress
	egress := p.Spec.Egress[:0]
	for _, rule := range p.Spec.Egress {
		before := len(rule.To)
		rule.To = slices.DeleteFunc(rule.To, retired)
		if before == 0 || len(rule.To) > 0 {
			egress = append(egress, rule)
		}
	}
	if len(egress) == 0 {
		egress = nil
	}
	p.Spec.Egress = egress
}

func template(key string) *netv1.NetworkPolicy { return compiledIngress()[key][0].DeepCopy() }

// GatewayCallerIngress returns the transport contract checked during gateway migration.
func GatewayCallerIngress() *netv1.NetworkPolicy { return template("gateway-callers") }

// TAPRIngress identifies the platform middleware receiver used during installation.
func TAPRIngress() *netv1.NetworkPolicy { return template("tapr-http") }

// LinkerdControlPlaneIngress returns both grants required before retiring the legacy mesh policy.
func LinkerdControlPlaneIngress() []*netv1.NetworkPolicy {
	return []*netv1.NetworkPolicy{template("linkerd-identity"), template("linkerd-discovery")}
}

// JWKSIngress identifies the gateway's authenticated key-discovery transport.
func JWKSIngress() *netv1.NetworkPolicy {
	p := template("gateway-jwks-ingress")
	p.Name = Prefix + p.Name
	return p
}

func tenantName(ns string) string {
	t, ok := strings.CutPrefix(ns, "user-system-")
	if !ok || len(t) > 51 || len(validation.IsDNS1123Label(t)) != 0 {
		return ""
	}
	return t
}

var validVersion = map[string]string{"Server": "policy.linkerd.io/v1beta3", "AuthorizationPolicy": "policy.linkerd.io/v1alpha1", "MeshTLSAuthentication": "policy.linkerd.io/v1alpha1", "Service": "v1", "HTTPRoute": "gateway.networking.k8s.io/v1"}

// MeshPolicies projects only built-in routes, listeners and ServiceAccount identities.
// Its inputs are the live resources in one namespace, or the same objects rendered
// by the installer when it verifies a staged rollout. Arbitrary ports are never inputs.
func MeshPolicies(namespace string, objects []unstructured.Unstructured) []netv1.NetworkPolicy {
	return meshPolicies(namespace, objects, false, false)
}

// LiveMeshPolicies requires current, accepted receivers before opening L4.
// Offline manifest inventory has no Linkerd status yet.
func LiveMeshPolicies(namespace string, objects []unstructured.Unstructured, direct bool) []netv1.NetworkPolicy {
	return meshPolicies(namespace, objects, true, direct)
}

func meshIndex(namespace string, objects []unstructured.Unstructured) meshResources {
	resources := meshResources{}
	for i := range objects {
		o := &objects[i]

		if version := validVersion[o.GetKind()]; version != "" && version == o.GetAPIVersion() && o.GetNamespace() == namespace && o.GetDeletionTimestamp() == nil {
			resources[o.GetKind()+"/"+o.GetName()] = o
		}
	}
	return resources
}

func (resources meshResources) read(kind, name string) (*unstructured.Unstructured, error) {
	o := resources[kind+"/"+name]
	if o == nil {
		return nil, fmt.Errorf("missing %s/%s", kind, name)
	}
	return o, nil
}

func IntegrationSecretsReady(objects []unstructured.Unstructured) bool {
	return frameworkmesh.SecretsReceiver(frameworkmesh.IntegrationReaderRoute, meshIndex("os-protected", objects).read)
}

func meshPolicies(namespace string, objects []unstructured.Unstructured, live, direct bool) []netv1.NetworkPolicy {
	resources := meshIndex(namespace, objects)
	has := func(kind, name string) bool { return resources[kind+"/"+name] != nil }
	server := func(name string) bool {
		listener := rules.Receiver(name)
		port := int64(listener.Port)
		obj := resources["Server/"+name]
		if obj == nil {
			return false
		}
		selector, _, _ := unstructured.NestedStringMap(obj.Object, "spec", "podSelector", "matchLabels")
		protocol, _, _ := unstructured.NestedString(obj.Object, "spec", "proxyProtocol")
		mode, _, _ := unstructured.NestedString(obj.Object, "spec", "accessPolicy")
		number, _, _ := unstructured.NestedFieldNoCopy(obj.Object, "spec", "port")
		expressions, _, _ := unstructured.NestedSlice(obj.Object, "spec", "podSelector", "matchExpressions")
		return len(expressions) == 0 && maps.Equal(selector, listener.Selector) && protocol == "HTTP/1" && mode == "deny" && (number == port || number == float64(port) || number == int(port))
	}
	var out []netv1.NetworkPolicy
	read := resources.read
	parents := rules.AdditionalReceivers(namespace)
	if namespace == "os-platform" {
		parents = append(parents, "tapr-http")
	}
	for _, parent := range parents {
		if p := ProtectedIngress(parent, namespace, frameworkmesh.AcceptedCalls(parent, read)); p != nil {
			out = append(out, *p)
		}
	}
	if t := tenantName(namespace); t != "" {
		if authProxyService(resources["Service/authelia-backend"]) {
			out = append(out, tenantTemplate("tenant-auth-proxy", namespace, "user-space-"+t))
		}
		if server("systemserver-api") {
			out = append(out, tenantTemplate("tenant-systemserver", namespace, "user-space-"+t))
		}
	}

	if namespace != "os-framework" && namespace != "os-protected" {
		return out
	}

	if namespace == "os-protected" {
		if server("infisical-vault") && has("AuthorizationPolicy", "infisical-user-events") && resources.routeTargets("infisical-user-events", "infisical-vault") && (!live || frameworkmesh.SecretsReceiver(frameworkmesh.EventsRoute, read)) {
			out = append(out, *template("infisical-events"))
		}
		for key := range resources {
			if tenant, ok := strings.CutPrefix(key, "HTTPRoute/integration-space-account-"); ok && frameworkmesh.IntegrationSpaceReceiver(tenant, read) {
				source := meshedSelector(rules.WorkloadSelector("tenant-space.bfl"))
				target := meshedSelector(rules.WorkloadSelector("os-protected.integration"))
				p := tenantIngress("integration-space-account-"+tenant, namespace, target, netv1.NetworkPolicyIngressRule{Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}, From: []netv1.NetworkPolicyPeer{namespacedPeer("user-space-"+tenant, source)}})
				p.Labels[TenantSourceLabel] = tenant
				out = append(out, p)
			}
			tenant, ok := strings.CutPrefix(key, "HTTPRoute/"+frameworkmesh.DesktopSecretsPrefix)
			if !ok || !frameworkmesh.DesktopSecretsReceiver(tenant, read) {
				continue
			}
			source := meshedSelector(rules.WorkloadSelector("tenant-space.olares-app"))
			source["traffic.olares.io/platform-mesh"] = "true"
			target := meshedSelector(rules.Receiver("infisical-vault").Selector)
			target["traffic.olares.io/platform-mesh"] = "true"
			p := tenantIngress(frameworkmesh.DesktopSecretsPrefix+tenant, namespace, target,
				netv1.NetworkPolicyIngressRule{Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}, From: []netv1.NetworkPolicyPeer{namespacedPeer("user-space-"+tenant, source)}})
			p.Labels[TenantSourceLabel] = tenant
			out = append(out, p)
		}
		if direct {
			return out
		}
		ts, _ := resources.tenants(namespace, "infisical-", "infisical-provider-secrets", "infisical-vault")
		for _, t := range ts {
			if live && !frameworkmesh.ProviderSecretsReceiver(t, read) {
				continue
			}
			out = append(out, tenantIngress("infisical-"+t, namespace, meshedSelector(rules.WorkloadSelector("os-protected.infisical")), systemServerRule(t, TCP(rules.ProxyPort()))))
		}
		return out
	}

	filesTenants := map[string]bool{}
	for key := range resources {
		if tenant, ok := strings.CutPrefix(key, "HTTPRoute/"+frameworkmesh.MonitoringDesktopPrefix); ok && frameworkmesh.DesktopMonitoringReceiver(tenant, read) {
			p := tenantIngress(frameworkmesh.MonitoringDesktopPrefix+tenant, namespace, meshedSelector(rules.Receiver(frameworkmesh.MonitoringDesktopServer).Selector),
				netv1.NetworkPolicyIngressRule{Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}, From: []netv1.NetworkPolicyPeer{namespacedPeer("user-space-"+tenant, meshedSelector(rules.WorkloadSelector("tenant-space.olares-app")))}})
			p.Labels[TenantSourceLabel] = tenant
			out = append(out, p)
		}
		if rest, ok := strings.CutPrefix(key, "HTTPRoute/"+frameworkmesh.FilesDesktopPrefix); ok {
			entry, tenant, found := strings.Cut(rest, "-")
			if found && !filesTenants[tenant] && frameworkmesh.DesktopFilesReceiver(tenant, entry, read) {
				filesTenants[tenant] = true
				p := tenantIngress(frameworkmesh.FilesDesktopPrefix+tenant, namespace, meshedSelector(rules.Receiver(frameworkmesh.FilesDesktopServer).Selector),
					netv1.NetworkPolicyIngressRule{Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}, From: []netv1.NetworkPolicyPeer{namespacedPeer("user-space-"+tenant, meshedSelector(rules.WorkloadSelector("tenant-space.olares-app")))}})
				p.Labels[TenantSourceLabel] = tenant
				out = append(out, p)
			}
		}
		if tenant, ok := strings.CutPrefix(key, "HTTPRoute/market-desktop-"); ok && frameworkmesh.DesktopMarketReceiver(tenant, read) {
			p := tenantIngress("market-desktop-"+tenant, namespace, meshedSelector(rules.Receiver("market-backend").Selector),
				netv1.NetworkPolicyIngressRule{Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}, From: []netv1.NetworkPolicyPeer{namespacedPeer("user-space-"+tenant, meshedSelector(rules.WorkloadSelector("tenant-space.olares-app")))}})
			p.Labels[TenantSourceLabel] = tenant
			out = append(out, p)
		}
		tenant, ok := strings.CutPrefix(key, "HTTPRoute/auth-reset-")
		if !ok {
			continue
		}
		space := "user-space-" + tenant
		addTransport := func(name string, selector map[string]string, peers ...netv1.NetworkPolicyPeer) {
			p := tenantIngress(name+"-"+tenant, namespace, selector, netv1.NetworkPolicyIngressRule{Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}, From: peers})
			p.Labels[TenantSourceLabel] = tenant
			out = append(out, p)
		}
		settings, wizardVault, desktopVault := frameworkmesh.DesktopReceivers(tenant, read)
		if settings {
			addTransport("settings-api", meshedSelector(rules.Receiver("app-service-api").Selector), namespacedPeer(space, meshedSelector(rules.WorkloadSelector("tenant-space.olares-app"))))
		}
		var vaultPeers []netv1.NetworkPolicyPeer
		if wizardVault {
			vaultPeers = append(vaultPeers, namespacedPeer(space, meshedSelector(rules.WorkloadSelector("tenant-space.wizard"))))
		}
		if desktopVault {
			vaultPeers = append(vaultPeers, namespacedPeer(space, meshedSelector(rules.WorkloadSelector("tenant-space.olares-app"))))
		}
		if len(vaultPeers) > 0 {
			addTransport("vault-rpc", meshedSelector(rules.WorkloadSelector("os-framework.vault-server")), vaultPeers...)
		}
		if frameworkmesh.CheckTenantAuth(tenant, read) != nil {
			continue
		}
		var peers []netv1.NetworkPolicyPeer
		for _, selector := range rules.AuthPeers(tenant) {
			selector["linkerd.io/control-plane-ns"] = "os-mesh"
			peers = append(peers, namespacedPeer(space, selector))
		}
		if len(peers) > 0 {
			addTransport("auth-login", meshedSelector(rules.WorkloadSelector("os-framework.authelia-backend-strict")), peers...)
		}
	}
	if server("app-service-api") {
		out = append(out, *template("app-service-market"))
		for key := range resources {
			tenant, ok := strings.CutPrefix(key, "MeshTLSAuthentication/bfl-list-")
			if !ok || len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0 || tenant == "" || !resources.routeTargets("bfl-list-"+tenant, "app-service-api") || !has("AuthorizationPolicy", "bfl-list-"+tenant) {
				continue
			}
			refs, _, _ := unstructured.NestedSlice(resources[key].Object, "spec", "identityRefs")
			if len(refs) != 1 {
				continue
			}
			id, _ := refs[0].(map[string]any)
			if id["kind"] == "ServiceAccount" && id["name"] == "bytetrade-controller" && id["namespace"] == "user-space-"+tenant && (id["group"] == nil || id["group"] == "") {
				out = append(out, BFLAppListIngress(tenant))
			}
		}
		if has("AuthorizationPolicy", "settings-system-envs-gateway-save") && resources.routeTargets("settings-system-envs-gateway-save", "app-service-api") {
			out = append(out, *template("app-service-settings"))
		}
		ts, _ := resources.tenants(namespace, "market-app-progress-", "", "app-service-api")
		p := tenantIngress("olares-platform-systemserver-app-service-ingress", namespace, rules.Receiver("app-service-api").Selector)
		if len(ts) > 0 {
			rule := netv1.NetworkPolicyIngressRule{Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}}
			for _, t := range ts {
				rule.From = append(rule.From, namespacedPeer("user-system-"+t, meshedSelector(rules.WorkloadSelector("tenant-system.systemserver"))))
			}
			p.Spec.Ingress = []netv1.NetworkPolicyIngressRule{rule}
		}
		out = append(out, p)
	}
	if server("market-chart-repository") {
		p := template("market")
		ts, _ := resources.tenants(namespace, "market-provider-", "", "market-backend")
		for _, t := range ts {
			p.Spec.Ingress = append(p.Spec.Ingress, systemServerRule(t, TCP(rules.Receiver("market-backend").Port), TCP(rules.ProxyPort())))
		}
		out = append(out, *p)
	}
	if server("auth-backend-http") {
		ts, vault := resources.tenants(namespace, "auth-backend-", "", "auth-backend-http")
		p := netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "auth-backend-http-mesh", Namespace: namespace, Labels: map[string]string{OwnerLabel: Owner, "app.kubernetes.io/component": "auth-backend-http-mesh"}}, Spec: netv1.NetworkPolicySpec{
			PodSelector: meta.LabelSelector{MatchLabels: rules.WorkloadSelector("os-framework.authelia-backend-strict")}, PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		}}
		var peers []netv1.NetworkPolicyPeer
		if len(ts) > 0 {
			for i := range ts {
				ts[i] = "user-system-" + ts[i]
			}
			peers = append(peers, netv1.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{MatchExpressions: []meta.LabelSelectorRequirement{{Key: core.LabelMetadataName, Operator: meta.LabelSelectorOpIn, Values: ts}}}, PodSelector: &meta.LabelSelector{MatchLabels: meshedSelector(rules.WorkloadSelector("tenant-system.systemserver"))}})
		}
		if vault {
			peers = append(peers, netv1.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{MatchLabels: map[string]string{core.LabelMetadataName: namespace}}, PodSelector: &meta.LabelSelector{MatchLabels: meshedSelector(rules.WorkloadSelector("os-framework.vault-server"))}})
		}
		if len(peers) > 0 {
			p.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{From: peers, Ports: []netv1.NetworkPolicyPort{TCP(rules.Receiver("auth-backend-http").Port), TCP(rules.ProxyPort())}}}
		}
		native := protectedPeers(frameworkmesh.AcceptedCalls(frameworkmesh.AuthServer, read))
		if len(native) > 0 {
			p.Spec.Ingress = append(p.Spec.Ingress, netv1.NetworkPolicyIngressRule{From: native, Ports: []netv1.NetworkPolicyPort{TCP(rules.ProxyPort())}})
		}
		out = append(out, p)
	}
	return out
}

const TenantSourceLabel = "traffic.olares.io/source-tenant"
const BFLNamespaceUIDLabel = "traffic.olares.io/bfl-namespace-uid"

func BFLAppListIngress(tenant string) netv1.NetworkPolicy {
	p := tenantTemplate("tenant-bfl-list", "os-framework", "user-space-"+tenant)
	p.Name += "-" + tenant
	p.Labels[TenantSourceLabel] = tenant
	return p
}

func authProxyService(obj *unstructured.Unstructured) bool {
	if obj == nil {
		return false
	}
	var svc core.Service
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &svc); err != nil {
		return false
	}
	if svc.Spec.Type != core.ServiceTypeClusterIP || !maps.Equal(svc.Spec.Selector, map[string]string{"app": "systemserver"}) {
		return false
	}
	for _, p := range svc.Spec.Ports {
		if p.Protocol == core.ProtocolTCP && p.Port == 9091 && p.TargetPort == intstr.FromInt32(9091) {
			return true
		}
	}
	return false
}

type meshResources map[string]*unstructured.Unstructured

func (resources meshResources) routeTargets(name, server string) bool {
	route := resources["HTTPRoute/"+name]
	if route == nil {
		return false
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	for _, raw := range parents {
		ref, _ := raw.(map[string]any)
		if ref["group"] == "policy.linkerd.io" && ref["kind"] == "Server" && ref["name"] == server && (ref["namespace"] == nil || ref["namespace"] == route.GetNamespace()) {
			return true
		}
	}
	return false
}

func (resources meshResources) tenants(namespace, prefix, route, server string) ([]string, bool) {
	selected := map[string]bool{}
	vault := false
	for _, auth := range resources {
		name := auth.GetName()
		if auth.GetKind() != "AuthorizationPolicy" || auth.GetAPIVersion() != "policy.linkerd.io/v1alpha1" || auth.GetNamespace() != namespace || auth.GetDeletionTimestamp() != nil || !strings.HasPrefix(name, prefix) {
			continue
		}
		target, _, _ := unstructured.NestedStringMap(auth.Object, "spec", "targetRef")
		expectedRoute := route
		if expectedRoute == "" {
			expectedRoute = name
		}
		if target["group"] != "gateway.networking.k8s.io" || target["kind"] != "HTTPRoute" || target["name"] != expectedRoute || !resources.routeTargets(expectedRoute, server) {
			continue
		}
		refs, _, _ := unstructured.NestedSlice(auth.Object, "spec", "requiredAuthenticationRefs")
		if len(refs) != 1 {
			continue
		}
		ref, _ := refs[0].(map[string]any)
		if (ref["namespace"] != nil && ref["namespace"] != namespace) || ref["name"] != name || ref["group"] != "policy.linkerd.io" || ref["kind"] != "MeshTLSAuthentication" {
			continue
		}
		identity := resources["MeshTLSAuthentication/"+name]
		if identity == nil || identity.GetAPIVersion() != "policy.linkerd.io/v1alpha1" {
			continue
		}
		accounts, _, _ := unstructured.NestedSlice(identity.Object, "spec", "identityRefs")
		for _, raw := range accounts {
			sa, _ := raw.(map[string]any)
			ns, _ := sa["namespace"].(string)
			if (sa["group"] != nil && sa["group"] != "") || sa["kind"] != "ServiceAccount" {
				continue
			}
			if t := tenantName(ns); t != "" && sa["name"] == "bytetrade-sys-ops" && (prefix == "auth-backend-" || name == prefix+t) {
				selected[t] = true
			}
			if sa["name"] == "bfl-vault" && ns == "os-framework" {
				vault = true
			}
		}
	}
	return slices.Sorted(maps.Keys(selected)), vault
}

func TCP(port int32) netv1.NetworkPolicyPort {
	proto := core.ProtocolTCP
	p := intstr.FromInt32(port)
	return netv1.NetworkPolicyPort{Protocol: &proto, Port: &p}
}

// ClusterPodPeer selects ordinary Pods in any namespace by the immutable label
// maintained by Kubernetes. Rules using it still choose their target and ports.
func ClusterPodPeer() netv1.NetworkPolicyPeer {
	return netv1.NetworkPolicyPeer{NamespaceSelector: &meta.LabelSelector{
		MatchExpressions: []meta.LabelSelectorRequirement{{Key: core.LabelMetadataName, Operator: meta.LabelSelectorOpExists}},
	}}
}

// InternalIngress leaves TCP closed except at the sidecar listener. Workloads
// with a narrower transport contract keep their own peer selectors. Tenant
// namespaces never inherit another tenant's mesh or datagram access.
func InternalIngress(ns *core.Namespace) []netv1.NetworkPolicy {
	namespace := ns.Name
	// Even an allowlist alone isolates the selected Pods under Kubernetes NP.
	if namespace == GPUNamespace {
		return nil
	}
	peers := []netv1.NetworkPolicyPeer{ClusterPodPeer()}
	// Only Kubernetes' immutable namespace name establishes the system/space
	// pair. Application namespaces receive their same-namespace grant until
	// their explicit route or access grants are installed.
	tenant := tenantName(namespace)
	if space, ok := strings.CutPrefix(namespace, "user-space-"); ok {
		tenant = tenantName("user-system-" + space)
	}
	if tenant != "" {
		peers = []netv1.NetworkPolicyPeer{{NamespaceSelector: &meta.LabelSelector{MatchExpressions: []meta.LabelSelectorRequirement{{
			Key: core.LabelMetadataName, Operator: meta.LabelSelectorOpIn, Values: []string{"user-space-" + tenant, "user-system-" + tenant},
		}}}}}
	} else if !rules.ClusterUDP(namespace) {
		peers = []netv1.NetworkPolicyPeer{{PodSelector: &meta.LabelSelector{}}}
	}
	build := func(name string, target meta.LabelSelector, ports []netv1.NetworkPolicyPort) netv1.NetworkPolicy {
		return netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{OwnerLabel: Owner}}, Spec: netv1.NetworkPolicySpec{PodSelector: target, PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}, Ingress: []netv1.NetworkPolicyIngressRule{{From: peers, Ports: ports}}}}
	}
	udp := core.ProtocolUDP
	port, datagrams, target := rules.NamespaceTransport()
	result := []netv1.NetworkPolicy{build("internal-udp", datagrams, []netv1.NetworkPolicyPort{{Protocol: &udp}})}
	// Limit the common listener to meshed peers in the same tenant or namespace.
	peers = slices.Clone(peers)
	if tenant == "" {
		peers = []netv1.NetworkPolicyPeer{{}}
	}
	for i := range peers {
		peers[i].PodSelector = &meta.LabelSelector{MatchLabels: map[string]string{"linkerd.io/control-plane-ns": "os-mesh"}}
	}
	result = append(result, build("internal-mesh", target, []netv1.NetworkPolicyPort{TCP(port)}))
	return result
}

func IsDeny(p *netv1.NetworkPolicy) bool {
	return p != nil && p.DeletionTimestamp == nil && p.Labels[OwnerLabel] == Owner && len(p.Spec.PodSelector.MatchExpressions) == 0 && len(p.Spec.PodSelector.MatchLabels) == 0 && slices.Equal(p.Spec.PolicyTypes, []netv1.PolicyType{netv1.PolicyTypeIngress}) && len(p.Spec.Ingress) == 0
}

// RetiredGPUIngress identifies the three namespace defaults written by Olares.
// Independently scoped policies remain authoritative in the GPU namespace.
func RetiredGPUIngress(p *netv1.NetworkPolicy) bool {
	if p.Namespace != GPUNamespace || len(p.OwnerReferences) != 0 || p.Annotations["meta.helm.sh/release-name"] != "" || p.Annotations["helm.sh/hook"] != "" ||
		!slices.Equal(p.Spec.PolicyTypes, []netv1.PolicyType{netv1.PolicyTypeIngress}) || len(p.Spec.Egress) != 0 {
		return false
	}
	owner := p.Labels[OwnerLabel]
	switch p.Name {
	case NamespaceDenyIngress:
		if owner == "app-service" {
			return len(p.Spec.PodSelector.MatchLabels) == 0 && len(p.Spec.PodSelector.MatchExpressions) == 0 && len(p.Spec.Ingress) == 0
		}
	case Prefix + "internal-mesh", Prefix + "internal-udp":
	default:
		return false
	}
	return owner == Owner || owner == "olares-network-policy"
}

var legacyNamespaceGrants = []string{
	"app-np", "shared-np", "middleware-np", "shared-entrance-np", "underlayer-system-np", "others-np",
	"os-system-np", "files-np", "system-provider-np", "system-middleware-np", "opentelemetry-collector-np",
	"os-network-np", "os-protected-np", "user-space-np", "user-system-np",
}

// LegacyNamespaceGrants includes absent policies referenced in stored upgrade attestations.
func LegacyNamespaceGrants() []string { return slices.Clone(legacyNamespaceGrants) }

// LegacyIngressName lists retired namespace-wide ingress producers. Readiness
// and migration share the names so an additive allow cannot mask default deny.
func LegacyIngressName(name string) bool {
	if role, ok := strings.CutPrefix(name, "olares-namespace-"); ok && strings.HasSuffix(role, "-ingress") {
		name = strings.TrimSuffix(role, "-ingress") + "-np"
	}
	switch name {
	case "olares-traffic-group-same", "olares-traffic-group-from-gateway", "olares-traffic-group-from-mesh":
		return true
	}
	return slices.Contains(legacyNamespaceGrants, name)
}
