package networkpolicy

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"

	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
)

func TestClusterPodPeerRequiresTheKubernetesNamespaceLabel(t *testing.T) {
	peer := ClusterPodPeer()
	if peer.NamespaceSelector == nil || peer.PodSelector != nil || peer.IPBlock != nil {
		t.Fatalf("unexpected cluster peer: %+v", peer)
	}
	selector, err := meta.LabelSelectorAsSelector(peer.NamespaceSelector)
	if err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"kube-system", "user-space-alice", "app-created-later"} {
		if !selector.Matches(labels.Set{core.LabelMetadataName: ns}) {
			t.Fatalf("namespace %s missing from cluster peer", ns)
		}
	}
	if selector.Matches(labels.Set{}) || selector.Matches(labels.Set{"cluster": "true"}) {
		t.Fatal("cluster peer accepted a self-declared label")
	}
}

func TestRetiredGPUIngressOnlyMatchesPlatformDefaults(t *testing.T) {
	if got := InternalIngress(&core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-gpu"}}); len(got) != 0 {
		t.Fatal("namespace transport would isolate GPU Pods", got)
	}
	for _, tt := range []struct {
		name, owner string
		want        bool
	}{
		{NamespaceDenyIngress, Owner, true}, {"transport-internal-mesh", Owner, true},
		{"transport-internal-udp", "olares-network-policy", true}, {NamespaceDenyIngress, "app-service", true},
		{"transport-internal-mesh", "app-service", false}, {NamespaceDenyIngress, "gpu-operator", false},
		{"gpu-admin-only", Owner, false},
	} {
		p := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: tt.name, Namespace: "os-gpu", Labels: map[string]string{OwnerLabel: tt.owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
		if got := RetiredGPUIngress(p); got != tt.want {
			t.Fatalf("%s/%s: retired=%t, want %t", tt.owner, tt.name, got, tt.want)
		}
		for _, protect := range []func(*netv1.NetworkPolicy){
			func(p *netv1.NetworkPolicy) { p.Namespace = "os-gpu-test" },
			func(p *netv1.NetworkPolicy) { p.OwnerReferences = []meta.OwnerReference{{Name: "gpu-operator"}} },
			func(p *netv1.NetworkPolicy) { p.Annotations = map[string]string{"meta.helm.sh/release-name": "gpu"} },
			func(p *netv1.NetworkPolicy) { p.Annotations = map[string]string{"helm.sh/hook": "pre-install"} },
			func(p *netv1.NetworkPolicy) { p.Spec.PolicyTypes = append(p.Spec.PolicyTypes, netv1.PolicyTypeEgress) },
		} {
			other := p.DeepCopy()
			protect(other)
			if RetiredGPUIngress(other) {
				t.Fatalf("matched independent policy: %+v", other)
			}
		}
	}
}

func TestTenantTransportNeverTrustsAPeerOwnerLabel(t *testing.T) {
	for _, target := range []string{"user-space-alice", "user-system-alice"} {
		ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: target, Labels: map[string]string{"bytetrade.io/ns-owner": "bob"}}}
		policies := InternalIngress(ns)
		if len(policies) != 2 {
			t.Fatal(policies)
		}
		for _, p := range policies {
			rule := p.Spec.Ingress[0]
			if len(rule.From) != 1 || len(rule.Ports) != 1 || rule.From[0].NamespaceSelector == nil || rule.From[0].IPBlock != nil {
				t.Fatal(rule)
			}
			sel, err := meta.LabelSelectorAsSelector(rule.From[0].NamespaceSelector)
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range map[string]bool{"user-space-alice": true, "user-system-alice": true, "user-space-bob": false, "user-system-bob": false, "app-alice": false} {
				if sel.Matches(labels.Set{core.LabelMetadataName: name, "bytetrade.io/ns-owner": "alice"}) != want {
					t.Fatalf("%s <- %s expected allow=%t", target, name, want)
				}
			}
			port := rule.Ports[0]
			switch p.Name {
			case "internal-udp":
				if *port.Protocol != core.ProtocolUDP || port.Port != nil {
					t.Fatal(port)
				}
			case "internal-mesh":
				if *port.Protocol != core.ProtocolTCP || port.Port == nil || port.Port.IntVal != 4143 {
					t.Fatal(port)
				}
				dst, err := meta.LabelSelectorAsSelector(&p.Spec.PodSelector)
				if err != nil {
					t.Fatal(err)
				}
				meshed := labels.Set{"linkerd.io/control-plane-ns": "os-mesh"}
				if !dst.Matches(meshed) || dst.Matches(labels.Set{}) {
					t.Fatal("wrong sidecar scope")
				}
				for _, app := range []string{"systemserver", "infisical", "authelia-backend", "appstore", "tapr-middleware"} {
					other := maps.Clone(meshed)
					other["app"] = app
					if dst.Matches(other) {
						t.Fatalf("generic ingress selects %s", app)
					}
				}
			default:
				t.Fatal(p.Name)
			}
		}
		ns.Labels["traffic.olares.io/http-mesh-convergence"] = "required"
		if got := InternalIngress(ns); !reflect.DeepEqual(got, policies) {
			t.Fatal("legacy convergence label changed tenant ingress")
		}
	}
	for _, ns := range []string{"app-alice", "os-unregistered"} {
		p := InternalIngress(&core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, Labels: map[string]string{"bytetrade.io/ns-owner": "alice"}}})
		for _, item := range p {
			peer := item.Spec.Ingress[0].From[0]
			if peer.PodSelector == nil || peer.NamespaceSelector != nil {
				t.Fatalf("new namespace %s accepted another namespace", ns)
			}
		}
	}
}

func TestMeshTransportFollowsAuthorizationAndRevocation(t *testing.T) {
	const ns = "os-framework"
	obj := func(kind, name, api string, spec map[string]any) unstructured.Unstructured {
		return unstructured.Unstructured{Object: map[string]any{"kind": kind, "apiVersion": api, "metadata": map[string]any{"name": name, "namespace": ns}, "spec": spec}}
	}
	server := obj("Server", "market-chart-repository", "policy.linkerd.io/v1beta3", map[string]any{"accessPolicy": "deny", "proxyProtocol": "HTTP/1", "port": int64(82), "podSelector": map[string]any{"matchLabels": map[string]any{"app": "appstore", "traffic.olares.io/market-backend-mtls": "required"}}})
	grant := func(tenant, saTenant string) []unstructured.Unstructured {
		name := "market-provider-" + tenant
		ref := map[string]any{"name": name, "kind": "MeshTLSAuthentication", "group": "policy.linkerd.io"}
		return []unstructured.Unstructured{
			obj("HTTPRoute", name, "gateway.networking.k8s.io/v1", map[string]any{"parentRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "market-backend"}}}),
			obj("MeshTLSAuthentication", name, "policy.linkerd.io/v1alpha1", map[string]any{"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "name": "bytetrade-sys-ops", "namespace": "user-system-" + saTenant}}}),
			obj("AuthorizationPolicy", name, "policy.linkerd.io/v1alpha1", map[string]any{"targetRef": map[string]any{"name": name, "kind": "HTTPRoute", "group": "gateway.networking.k8s.io"}, "requiredAuthenticationRefs": []any{ref}}),
		}
	}
	alice, bob := grant("alice", "alice"), grant("bob", "bob")
	for _, tc := range []struct {
		name    string
		objects []unstructured.Unstructured
		want    []string
	}{
		{"unconfigured", nil, nil},
		{"no tenants", []unstructured.Unstructured{server}, []string{}},
		{"two tenants", slices.Concat([]unstructured.Unstructured{server}, bob, alice), []string{"user-system-alice", "user-system-bob"}},
		{"revoked identity", slices.Concat([]unstructured.Unstructured{server, bob[0], bob[2]}, alice), []string{"user-system-alice"}},
		{"mismatched tenant", slices.Concat([]unstructured.Unstructured{server}, grant("alice", "bob")), []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := MeshPolicies(ns, tc.objects)
			if tc.want == nil {
				if len(got) != 0 {
					t.Fatal(got)
				}
				return
			}
			if len(got) != 1 || got[0].Name != "market-backend-mtls-ingress" || len(got[0].Spec.Ingress) != 2+len(tc.want) {
				t.Fatal(got)
			}
			for i, name := range tc.want {
				rule := got[0].Spec.Ingress[2+i]
				peer := rule.From[0]
				if len(rule.From) != 1 || peer.NamespaceSelector.MatchLabels[core.LabelMetadataName] != name || peer.PodSelector.MatchLabels["app"] != "systemserver" || len(rule.Ports) != 2 {
					t.Fatal(rule)
				}
			}
		})
	}
	now := meta.Now()
	server.SetDeletionTimestamp(&now)
	if got := MeshPolicies(ns, append(alice, server)); len(got) != 0 {
		t.Fatal("terminating listener still granted access")
	}
}

func TestCatalogAndDenyOwnership(t *testing.T) {
	for _, ns := range []string{"os-framework", "os-gateway", "os-mesh", "os-network", "os-platform", "os-protected"} {
		found := map[string]bool{}
		for _, p := range Static(ns) {
			if p.Namespace != ns || p.Labels[OwnerLabel] != Owner || found[p.Name] {
				t.Fatal(p.ObjectMeta)
			}
			found[p.Name] = true
			for _, r := range p.Spec.Ingress {
				if len(r.Ports) == 0 {
					t.Fatalf("unbounded TCP at %s/%s", ns, p.Name)
				}
			}
		}
	}
	p := JWKSIngress()
	p.Labels[OwnerLabel] = "changed"
	if JWKSIngress().Labels[OwnerLabel] != Owner {
		t.Fatal("catalog aliased mutable state")
	}
	deny := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Labels: map[string]string{OwnerLabel: Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	if !IsDeny(deny) {
		t.Fatal("missing deny")
	}
	deny.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{}}
	if IsDeny(deny) {
		t.Fatal("allow-all accepted as deny")
	}
}

func TestBootstrapAPIPolicyTracksReadyIPv4AndIPv6Backends(t *testing.T) {
	key := meta.ObjectMeta{Namespace: "default", Name: "kubernetes"}
	svc := &core.Service{ObjectMeta: key, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, ClusterIPs: []string{"10.43.0.1", "fd00::1"}, Ports: []core.ServicePort{{Name: "https", Protocol: core.ProtocolTCP, Port: 443}}}}
	eps := &core.Endpoints{ObjectMeta: key}
	ready := func(want bool) {
		t.Helper()
		if got := KubernetesAPIDestinationsReady(svc, eps); got != want {
			t.Fatalf("ready=%t want=%t", got, want)
		}
	}
	ready(false)
	subset := core.EndpointSubset{NotReadyAddresses: []core.EndpointAddress{{IP: "192.0.2.4"}}, Ports: []core.EndpointPort{{Name: "https", Protocol: core.ProtocolTCP, Port: 6443}}}
	eps.Subsets = []core.EndpointSubset{subset}
	ready(false)
	eps.Subsets[0].Addresses = []core.EndpointAddress{{IP: "192.0.2.5"}, {IP: "fd00::2"}}
	ready(true)
	got := map[string]int32{}
	for _, rule := range KubernetesAPIEgress(svc, eps) {
		got[rule.To[0].IPBlock.CIDR] = rule.Ports[0].Port.IntVal
	}
	if !maps.Equal(got, map[string]int32{"10.43.0.1/32": 443, "fd00::1/128": 443, "192.0.2.5/32": 6443, "fd00::2/128": 6443}) {
		t.Fatal(got)
	}
	eps.Subsets[0].Addresses = []core.EndpointAddress{{IP: "127.0.0.1"}, {IP: "bad"}}
	ready(false)
	eps.Subsets[0].Addresses = []core.EndpointAddress{{IP: "192.0.2.9"}}
	eps.Subsets[0].Ports[0].Protocol = core.ProtocolUDP
	ready(false)
	svc.Spec.Selector = map[string]string{"app": "other"}
	if len(KubernetesAPIEgress(svc, eps)) != 0 {
		t.Fatal("untrusted API Service")
	}

}

func TestBootstrapListenersAndTenantSources(t *testing.T) {
	obj := func(ns, name, kind, version string, spec map[string]any) unstructured.Unstructured {
		return unstructured.Unstructured{Object: map[string]any{"apiVersion": version, "kind": kind, "metadata": map[string]any{"namespace": ns, "name": name}, "spec": spec}}
	}
	listener := func(ns, name string, port int64, selector map[string]any) unstructured.Unstructured {
		return obj(ns, name, "Server", "policy.linkerd.io/v1beta3", map[string]any{"proxyProtocol": "HTTP/1", "accessPolicy": "deny", "port": port, "podSelector": map[string]any{"matchLabels": selector}})
	}
	const tenant = "user-system-alice"
	svc := obj(tenant, "authelia-backend", "Service", "v1", map[string]any{"type": "ClusterIP", "selector": map[string]any{"app": "systemserver"}, "ports": []any{map[string]any{"protocol": "TCP", "port": int64(9091), "targetPort": int64(9091)}}})
	system := listener(tenant, "systemserver-api", 80, map[string]any{"app": "systemserver"})
	policies := MeshPolicies(tenant, []unstructured.Unstructured{svc, system})
	if len(policies) != 2 || policies[0].Name != "authelia-app-gateway" || policies[1].Namespace != tenant {
		t.Fatal(policies)
	}
	for _, tenant := range []string{"alice", "bob"} {
		namespace := "user-system-" + tenant
		svc.SetNamespace(namespace)
		system.SetNamespace(namespace)
		for _, p := range MeshPolicies(namespace, []unstructured.Unstructured{svc, system}) {
			if p.Namespace != namespace || p.Kind != "NetworkPolicy" || p.APIVersion != netv1.SchemeGroupVersion.String() {
				t.Fatal(p.ObjectMeta, p.TypeMeta)
			}
			peer := p.Spec.Ingress[0].From[1]
			selector, err := meta.LabelSelectorAsSelector(peer.NamespaceSelector)
			if err != nil || !selector.Matches(labels.Set{core.LabelMetadataName: "user-space-" + tenant}) ||
				selector.Matches(labels.Set{core.LabelMetadataName: "user-space-other", "bytetrade.io/ns-owner": tenant}) ||
				peer.PodSelector == nil || peer.PodSelector.MatchLabels["linkerd.io/control-plane-ns"] != "os-mesh" {
				t.Fatal(p.Name, tenant, peer, err)
			}
		}
	}
	svc.SetNamespace(tenant)
	_ = unstructured.SetNestedStringMap(svc.Object, map[string]string{"app": "other"}, "spec", "selector")
	if got := MeshPolicies(tenant, []unstructured.Unstructured{svc}); len(got) != 0 {
		t.Fatal(got)
	}
	wizard := listener("user-space-alice", "wizard-http", 80, map[string]any{"app": "wizard"})
	if got := MeshPolicies("user-space-alice", []unstructured.Unstructured{wizard}); len(got) != 0 {
		t.Fatal(got)
	}
	wizard.SetAPIVersion("example.org/v1")
	if got := MeshPolicies("user-space-alice", []unstructured.Unstructured{wizard}); len(got) != 0 {
		t.Fatal("accepted foreign Server type")
	}
	const ns = "os-framework"
	auth := listener(ns, "auth-backend-http", 9091, map[string]any{"app": "authelia-backend"})
	app := listener(ns, "app-service-api", 6755, map[string]any{"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required"})
	const policyAPI = "policy.linkerd.io/v1alpha1"
	grant := func(name, parent string, accounts []any) []unstructured.Unstructured {
		return []unstructured.Unstructured{
			obj(ns, name, "HTTPRoute", "gateway.networking.k8s.io/v1", map[string]any{"parentRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": parent}}}),
			obj(ns, name, "AuthorizationPolicy", policyAPI, map[string]any{"targetRef": map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": name}, "requiredAuthenticationRefs": []any{map[string]any{"kind": "MeshTLSAuthentication", "group": "policy.linkerd.io", "name": name}}}),
			obj(ns, name, "MeshTLSAuthentication", policyAPI, map[string]any{"identityRefs": accounts}),
		}
	}
	sa := map[string]any{"kind": "ServiceAccount", "namespace": tenant, "name": "bytetrade-sys-ops"}
	vault := map[string]any{"kind": "ServiceAccount", "namespace": ns, "name": "bfl-vault"}
	input := slices.Concat([]unstructured.Unstructured{auth, app}, grant("auth-backend-verify", "auth-backend-http", []any{sa, vault}), grant("market-app-progress-alice", "app-service-api", []any{sa}))
	byName := map[string]netv1.NetworkPolicy{}
	for _, policy := range MeshPolicies(ns, input) {
		byName[policy.Name] = policy
	}
	if auth := byName["auth-backend-http-mesh"]; len(auth.Spec.Ingress) != 1 || len(auth.Spec.Ingress[0].From) != 2 || len(auth.Spec.Ingress[0].Ports) != 2 {
		t.Fatalf("wrong Vault or tenant allow: %v", auth.Spec)
	}
	if app := byName["olares-platform-systemserver-app-service-ingress"]; len(app.Spec.Ingress) != 1 || app.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels[core.LabelMetadataName] != tenant {
		t.Fatal(app.Spec)
	}
	input[2].SetNamespace("user-system-bob")
	for _, policy := range MeshPolicies(ns, input) {
		if policy.Name == "auth-backend-http-mesh" && len(policy.Spec.Ingress) != 0 {
			t.Fatal("accepted a route from another namespace")
		}
	}
	for _, name := range []string{"others-np", "olares-namespace-files-ingress", "olares-traffic-group-from-mesh", "middleware-np"} {
		if !LegacyIngressName(name) {
			t.Fatal(name)
		}
	}
	if LegacyIngressName("olares-namespace-default-deny-ingress") || LegacyIngressName("user-policy") {
		t.Fatal("retiring unrelated policy")
	}
}

func TestDirectMeshTransportRequiresLiveTenantGrants(t *testing.T) {
	f := frameworkmesh.Framework{DirectAuth: true, Phase: frameworkmesh.StrictAPI, VaultPostOnly: true, Tenants: []frameworkmesh.Tenant{{Name: "alice"}}}
	objects, err := f.Objects()
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"alice", "bob"} {
		grants, err := frameworkmesh.DirectTenantGrants(tenant)
		if err != nil {
			t.Fatal(err)
		}
		objects = append(objects, grants...)
	}
	settings, err := frameworkmesh.DirectTenantSettings("bob")
	if err != nil {
		t.Fatal(err)
	}
	objects = append(objects, settings...)
	const rpc = "vault-public-rpc"
	for _, tenant := range []string{"alice", "bob"} {
		ns := "user-space-" + tenant
		for _, method := range []string{"POST", "OPTIONS"} {
			route, grant := rpc, "vault-rpc-"+tenant
			accounts := []map[string]string{{"namespace": ns, "name": "bfl-wizard"}}
			if method == "POST" {
				accounts = append(accounts, map[string]string{"namespace": ns, "name": "system-frontend"})
			} else {
				route, grant = rpc+"-preflight", "vault-preflight-"+tenant
			}
			var matches []any
			for _, p := range []string{"/server", "/server/"} {
				matches = append(matches, map[string]any{"method": method, "path": map[string]any{"type": "Exact", "value": p}})
			}
			objects = append(objects, frameworkmesh.ActivationObjects(rpc, route, grant, matches, accounts, tenant == "alice")...)
		}
	}
	for i := range objects {
		o := &objects[i]
		if o.GetKind() != "HTTPRoute" {
			continue
		}
		parents, _, _ := unstructured.NestedSlice(o.Object, "spec", "parentRefs")
		o.SetGeneration(2)
		o.Object["status"] = map[string]any{"parents": []any{map[string]any{"parentRef": parents[0], "controllerName": "linkerd.io/policy-controller", "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}}}}}
	}
	policies := func() map[string]netv1.NetworkPolicy {
		p := map[string]netv1.NetworkPolicy{}
		for _, n := range MeshPolicies("os-framework", objects) {
			p[n.Name] = n
		}
		return p
	}
	got := policies()
	for _, tenant := range []string{"alice", "bob"} {
		for _, prefix := range []string{"auth-login-", "settings-api-", "vault-rpc-"} {
			p := got[prefix+tenant]
			if p.Labels[TenantSourceLabel] != tenant || len(p.Spec.Ingress) != 1 {
				t.Fatalf("missing tenant transport: %s%s", prefix, tenant)
			}
			rule := p.Spec.Ingress[0]
			if len(rule.Ports) != 1 || rule.Ports[0].Port.IntVal != 4143 {
				t.Fatal(rule)
			}
			for _, peer := range rule.From {
				if peer.NamespaceSelector.MatchLabels[core.LabelMetadataName] != "user-space-"+tenant || peer.PodSelector.MatchLabels["linkerd.io/control-plane-ns"] != "os-mesh" {
					t.Fatal(peer)
				}
			}
		}
	}
	for i := range objects {
		o := &objects[i]
		if o.GetKind() == "HTTPRoute" && o.GetName() == "auth-reset-alice" {
			o.SetGeneration(3)
		}
		if o.GetKind() == "MeshTLSAuthentication" && o.GetName() == "settings-apps-bob" {
			o.Object["spec"] = map[string]any{"identities": []any{"*"}}
		}
	}
	// Only the desktop retains POST. The Wizard preflight identity is invalid.
	for i := range objects {
		o := &objects[i]
		if o.GetKind() != "MeshTLSAuthentication" {
			continue
		}
		switch o.GetName() {
		case "vault-rpc-alice":
			o.Object["spec"] = map[string]any{"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "namespace": "user-space-alice", "name": "system-frontend"}}}
		case "vault-preflight-alice":
			o.Object["spec"] = map[string]any{"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "namespace": "user-space-bob", "name": "bfl-wizard"}}}
		}
	}
	got = policies()
	if got["auth-login-alice"].Name != "" || got["settings-api-bob"].Name != "" || got["auth-login-bob"].Name == "" || got["settings-api-alice"].Name == "" {
		t.Fatal("stale or foreign permission affected another contract")
	}
	alice, bob := got["vault-rpc-alice"], got["vault-rpc-bob"]
	if len(alice.Spec.Ingress) != 1 || len(alice.Spec.Ingress[0].From) != 1 || alice.Spec.Ingress[0].From[0].PodSelector.MatchLabels["app"] != "olares-app" || len(bob.Spec.Ingress) != 1 || len(bob.Spec.Ingress[0].From) != 2 {
		t.Fatalf("incorrect surviving Vault transport: alice=%v, bob=%v", alice.Spec, bob.Spec)
	}
}

func TestRetireProxyWithdrawsLastPeerWithoutOpeningRule(t *testing.T) {
	proxy := namespacedPeer("user-system-alice", meshedApp("systemserver"))
	native := namespacedPeer("user-space-alice", meshedApp("olares-app"))
	p := netv1.NetworkPolicy{Spec: netv1.NetworkPolicySpec{Ingress: []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{proxy}}, {From: []netv1.NetworkPolicyPeer{native, proxy}}}, Egress: []netv1.NetworkPolicyEgressRule{{To: []netv1.NetworkPolicyPeer{proxy}}}}}
	WithdrawTenantProxy(&p)
	if len(p.Spec.Egress) != 0 || len(p.Spec.Ingress) != 1 || len(p.Spec.Ingress[0].From) != 1 || p.Spec.Ingress[0].From[0].PodSelector.MatchLabels["app"] != "olares-app" {
		t.Fatal(p.Spec)
	}
	p.Spec.PodSelector.MatchLabels = map[string]string{"app": "systemserver"}
	WithdrawTenantProxy(&p)
	if len(p.Spec.Ingress)+len(p.Spec.Egress) != 0 {
		t.Fatal("retired workload retained a grant")
	}
}

func TestMarketDesktopTransportFollowsTheAcceptedTenantGrant(t *testing.T) {
	f := frameworkmesh.Framework{DirectAuth: true, Phase: frameworkmesh.StrictMarket, Tenants: []frameworkmesh.Tenant{{Name: "alice", MarketReader: true}}}
	objects, err := f.MarketObjects()
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if o.GetName() == "market-provider-alice" || o.GetName() == "market-desktop-alice" {
			t.Fatal("installer inventory recreated a desktop grant")
		}
	}
	for _, tenant := range []string{"alice", "bob"} {
		group := frameworkmesh.DesktopMarketGrant(tenant, tenant == "alice")
		route := &group[0]
		route.SetGeneration(2)
		parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
		route.Object["status"] = map[string]any{"parents": []any{map[string]any{"parentRef": parents[0], "controllerName": "linkerd.io/policy-controller", "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}}}}}
		objects = append(objects, group...)
	}
	check := func(alice bool) {
		t.Helper()
		found := map[string]bool{}
		for _, p := range MeshPolicies("os-framework", objects) {
			tenant := p.Labels[TenantSourceLabel]
			if tenant == "" {
				continue
			}
			found[tenant] = true
			wantPeer := namespacedPeer("user-space-"+tenant, meshedApp("olares-app"))
			if p.Name != "market-desktop-"+tenant || !reflect.DeepEqual(p.Spec.Ingress, []netv1.NetworkPolicyIngressRule{{Ports: []netv1.NetworkPolicyPort{TCP(4143)}, From: []netv1.NetworkPolicyPeer{wantPeer}}}) {
				t.Fatal("unexpected transport", p)
			}
		}
		if found["alice"] != alice || !found["bob"] {
			t.Fatal("unexpected tenant permissions", found)
		}
	}
	check(true)
	for i := range objects {
		if objects[i].GetName() == "market-desktop-alice" && objects[i].GetKind() == "HTTPRoute" {
			objects[i].SetGeneration(3)
			check(false)
			objects[i].SetGeneration(2)
		}
	}
	objects = slices.DeleteFunc(objects, func(o unstructured.Unstructured) bool {
		return o.GetName() == "market-desktop-alice" && o.GetKind() == "AuthorizationPolicy"
	})
	check(false)
}

func meshedApp(app string) map[string]string {
	return map[string]string{"app": app, "linkerd.io/control-plane-ns": "os-mesh"}
}

func TestMonitoringTransportFollowsTheAcceptedTenantGrant(t *testing.T) {
	objects := frameworkmesh.DesktopMonitoringGrants("alice")
	if len(objects) != 4 {
		t.Fatalf("expected a route, identity, authorization and receiver, got %d", len(objects))
	}
	route := &objects[0]
	route.SetGeneration(2)
	rules, _, err := unstructured.NestedSlice(route.Object, "spec", "rules")
	if err != nil || len(rules) != 1 {
		t.Fatalf("unexpected Monitoring HTTP route: %v, %v", rules, err)
	}
	matches := rules[0].(map[string]any)["matches"].([]any)
	for _, value := range matches {
		match := value.(map[string]any)
		path := match["path"].(map[string]any)
		if match["method"] != "GET" || path["type"] != "Exact" {
			t.Fatalf("unexpected Monitoring capability: %v", match)
		}
		if name := path["value"].(string); strings.Contains(name, "/users/") && !strings.HasSuffix(name, "/users/alice") {
			t.Fatalf("unexpected Monitoring user scope in %s", name)
		}
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	route.Object["status"] = map[string]any{"parents": []any{map[string]any{"parentRef": parents[0], "controllerName": "linkerd.io/policy-controller", "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}}}}}
	policies := MeshPolicies("os-framework", objects)
	if len(policies) != 1 || policies[0].Name != "monitoring-desktop-alice" {
		t.Fatalf("unexpected policies: %v", policies)
	}
	want := []netv1.NetworkPolicyIngressRule{{Ports: []netv1.NetworkPolicyPort{TCP(4143)}, From: []netv1.NetworkPolicyPeer{namespacedPeer("user-space-alice", meshedApp("olares-app"))}}}
	if !reflect.DeepEqual(policies[0].Spec.Ingress, want) {
		t.Fatalf("unexpected Monitoring ingress: %v", policies[0].Spec.Ingress)
	}
	objects[1] = frameworkmesh.DesktopMonitoringGrants("bob")[1]
	objects[1].SetName("monitoring-desktop-alice")
	if got := MeshPolicies("os-framework", objects); len(got) != 0 {
		t.Fatalf("another tenant's identity enabled transport: %v", got)
	}
}
