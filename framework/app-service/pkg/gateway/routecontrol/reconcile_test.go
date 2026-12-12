package routecontrol

import (
	"context"
	"maps"
	"reflect"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func mustHTTPRouteSectionName(t *testing.T, route *unstructured.Unstructured) string {
	t.Helper()
	parentRefs, found, err := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if err != nil || !found || len(parentRefs) == 0 {
		t.Fatalf("spec.parentRefs missing: found=%v err=%v", found, err)
	}
	parentRef, ok := parentRefs[0].(map[string]any)
	if !ok {
		t.Fatalf("parentRefs[0] type = %T, want map[string]any", parentRefs[0])
	}
	section, ok := parentRef["sectionName"].(string)
	if !ok {
		t.Fatalf("parentRefs[0].sectionName type = %T, want string", parentRef["sectionName"])
	}
	return section
}

func mustHTTPRouteParentRef(t *testing.T, route *unstructured.Unstructured) map[string]any {
	t.Helper()
	parentRefs, found, err := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if err != nil || !found || len(parentRefs) == 0 {
		t.Fatalf("spec.parentRefs missing: found=%v err=%v", found, err)
	}
	parentRef, ok := parentRefs[0].(map[string]any)
	if !ok {
		t.Fatalf("parentRefs[0] type = %T, want map[string]any", parentRefs[0])
	}
	return parentRef
}

func mustHTTPRouteParentSections(t *testing.T, route *unstructured.Unstructured) []string {
	t.Helper()
	parentRefs, found, err := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if err != nil || !found || len(parentRefs) == 0 {
		t.Fatalf("spec.parentRefs missing: found=%v err=%v", found, err)
	}
	out := make([]string, 0, len(parentRefs))
	for i, item := range parentRefs {
		ref, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("parentRefs[%d] type = %T", i, item)
		}
		section, _ := ref["sectionName"].(string)
		out = append(out, section)
	}
	return out
}

func mustIncludeParentSection(t *testing.T, route *unstructured.Unstructured, want string) {
	t.Helper()
	for _, s := range mustHTTPRouteParentSections(t, route) {
		if s == want {
			return
		}
	}
	t.Fatalf("parentRefs sections = %v, want include %q", mustHTTPRouteParentSections(t, route), want)
}

func testScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := app.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := srrv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := discoveryv1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := networkingv1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	gw := schema.GroupVersion{Group: "gateway.networking.k8s.io", Version: "v1"}
	s.AddKnownTypeWithName(gw.WithKind("HTTPRoute"), &unstructured.Unstructured{})
	s.AddKnownTypeWithName(gw.WithKind("HTTPRouteList"), &unstructured.UnstructuredList{})
	rg := schema.GroupVersion{Group: "gateway.networking.k8s.io", Version: "v1beta1"}
	s.AddKnownTypeWithName(rg.WithKind("ReferenceGrant"), &unstructured.Unstructured{})
	s.AddKnownTypeWithName(rg.WithKind("ReferenceGrantList"), &unstructured.UnstructuredList{})
	eg := schema.GroupVersion{Group: "gateway.envoyproxy.io", Version: "v1alpha1"}
	s.AddKnownTypeWithName(eg.WithKind("BackendTrafficPolicy"), &unstructured.Unstructured{})
	s.AddKnownTypeWithName(eg.WithKind("BackendTrafficPolicyList"), &unstructured.UnstructuredList{})
	s.AddKnownTypeWithName(entryPatchGVK, &unstructured.Unstructured{})
	s.AddKnownTypeWithName(eg.WithKind("EnvoyPatchPolicyList"), &unstructured.UnstructuredList{})
	s.AddKnownTypeWithName(eg.WithKind("SecurityPolicy"), &unstructured.Unstructured{})
	s.AddKnownTypeWithName(eg.WithKind("SecurityPolicyList"), &unstructured.UnstructuredList{})
	return s
}

func mustHTTPRouteFirstRule(t *testing.T, route *unstructured.Unstructured) map[string]any {
	t.Helper()
	rules, found, err := unstructured.NestedSlice(route.Object, "spec", "rules")
	if err != nil || !found || len(rules) == 0 {
		t.Fatalf("spec.rules missing: found=%v err=%v", found, err)
	}
	rule, ok := rules[0].(map[string]any)
	if !ok {
		t.Fatalf("rules[0] type=%T, want map[string]any", rules[0])
	}
	return rule
}

func TestResolveServicePort(t *testing.T) {
	svc := &corev1.Service{Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{
		{Name: "http", Port: 80, Protocol: corev1.ProtocolTCP},
		{Name: "metrics", Port: 9090, Protocol: corev1.ProtocolTCP},
	}}}
	if p, err := resolveServicePort(svc, srrv1alpha1.UpstreamRef{Port: 9090}); err != nil || p != 9090 {
		t.Errorf("by port = %d, %v", p, err)
	}
	if p, err := resolveServicePort(svc, srrv1alpha1.UpstreamRef{PortName: "http"}); err != nil || p != 80 {
		t.Errorf("by name = %d, %v", p, err)
	}
	if p, err := resolveServicePort(svc, srrv1alpha1.UpstreamRef{}); err != nil || p != 80 {
		t.Errorf("default = %d, %v", p, err)
	}
	if _, err := resolveServicePort(svc, srrv1alpha1.UpstreamRef{Port: 1234}); err == nil {
		t.Error("missing port should error")
	}
}

func TestReconcileSharedRouteGatewayMode(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-demo-web", Namespace: "demo-shared", UID: "uid-1"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"ab12cd34.shared.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	res, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr)
	if err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}
	if res.Status != metav1.ConditionTrue || res.HTTPRouteName != "shared-demo-web" {
		t.Fatalf("result = %+v", res)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-web"}, route); err != nil {
		t.Fatalf("HTTPRoute not created: %v", err)
	}
	if got := mustHTTPRouteSectionName(t, route); got != "http" {
		t.Fatalf("HTTPRoute sectionName = %q, want http", got)
	}
	mustIncludeParentSection(t, route, l4MTLSGatewaySectN)

	var policies networkingv1.NetworkPolicyList
	if err := c.List(context.Background(), &policies, client.MatchingLabels{routeTransportLabel: transportLabels(client.ObjectKeyFromObject(srr))[routeTransportLabel]}); err != nil || len(policies.Items) != 0 {
		t.Fatalf("route acquired its own transport: %v %v", policies.Items, err)
	}

}

func TestReconcileSharedRouteGatewayModeApplicationSection(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-demo-app",
			Namespace: "demo-shared",
			UID:       "uid-app",
			Annotations: map[string]string{
				gateway.AnnotationExtAuthUser: "alice",
			},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns:  []string{"app.viewer.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	res, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr)
	if err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}
	if res.Status != metav1.ConditionTrue {
		t.Fatalf("result status = %s, want True", res.Status)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-app"}, route); err != nil {
		t.Fatalf("HTTPRoute not created: %v", err)
	}
	parentRef := mustHTTPRouteParentRef(t, route)
	if got := parentRef["namespace"]; got != "os-gateway" {
		t.Fatalf("parentRefs[0].namespace = %v, want os-gateway", got)
	}
	if got := parentRef["name"]; got != "app-gateway" {
		t.Fatalf("parentRefs[0].name = %v, want app-gateway", got)
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if len(parents) != 1 || mustHTTPRouteSectionName(t, route) != l4MTLSGatewaySectN {
		t.Fatalf("protected HTTPRoute must be Entry-only, got %v", parents)
	}

	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(securityPolicyGVK)
	if err := c.Get(context.Background(), types.NamespacedName{
		Namespace: "demo-shared", Name: "shared-demo-app-extauth",
	}, policy); err != nil {
		t.Fatalf("ExtAuth SecurityPolicy not created: %v", err)
	}
}

func TestReconcileSharedRouteGatewayModeEmptyEntranceClassDefaultsToShared(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-demo-empty", Namespace: "demo-shared", UID: "uid-empty"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:    srrv1alpha1.RouteModeGateway,
			HostPatterns: []string{"empty.shared.olares.com"},
			Upstream:     srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-empty"}, route); err != nil {
		t.Fatalf("HTTPRoute not created: %v", err)
	}
	if got := mustHTTPRouteSectionName(t, route); got != "http" {
		t.Fatalf("HTTPRoute sectionName = %q, want http for empty EntranceClass", got)
	}
	mustIncludeParentSection(t, route, l4MTLSGatewaySectN)
}

func TestReconcileSharedRouteGatewayModeApplicationHostContracts(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	const pattern = "console.example.net"
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-demo-app-host",
			Namespace: "demo-shared",
			UID:       "uid-app-host",
			Annotations: map[string]string{
				gateway.AnnotationExtAuthUser: "alice",
			},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns:  []string{pattern},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-app-host"}, route); err != nil {
		t.Fatalf("HTTPRoute not created: %v", err)
	}

	hostnames, found, err := unstructured.NestedSlice(route.Object, "spec", "hostnames")
	if err != nil || !found || len(hostnames) != 1 {
		t.Fatalf("spec.hostnames invalid: found=%v len=%d err=%v", found, len(hostnames), err)
	}
	if hostnames[0] != pattern {
		t.Fatalf("hostname = %v, want exact authority %s", hostnames[0], pattern)
	}
}

func TestReconcileSharedRouteGatewayModeApplicationMultiEntranceHostPattern(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	const pattern = "console.example.net"
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-e3111194-terminal",
			Namespace: "demo-shared",
			UID:       "uid-app-multi",
			Annotations: map[string]string{
				gateway.AnnotationExtAuthUser: "alice",
			},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns:  []string{pattern},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	res, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr)
	if err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}
	if res.Status != metav1.ConditionTrue {
		t.Fatalf("result status = %s, want True (%s)", res.Status, res.Message)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "app-e3111194-terminal"}, route); err != nil {
		t.Fatalf("HTTPRoute not created: %v", err)
	}
	hostnames, found, err := unstructured.NestedSlice(route.Object, "spec", "hostnames")
	if err != nil || !found || len(hostnames) != 1 {
		t.Fatalf("spec.hostnames invalid: found=%v len=%d err=%v", found, len(hostnames), err)
	}
	if hostnames[0] != pattern {
		t.Fatalf("hostname = %v, want exact authority %s", hostnames[0], pattern)
	}
}

func TestReconcileSharedRouteGatewayModeApplicationBootstrapReady(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "shared-demo-app-bootstrap",
			Namespace: "demo-shared",
			UID:       "uid-app-bootstrap",
			Annotations: map[string]string{
				gateway.AnnotationExtAuthUser: "alice",
			},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns:  []string{"console.example.net"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	res, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr)
	if err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}
	if res.Status != metav1.ConditionTrue || res.Reason != ReasonReconciled {
		t.Fatalf("result = %+v, want Ready=True/Reconciled", res)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-app-bootstrap"}, route); err != nil {
		t.Fatalf("HTTPRoute not created: %v", err)
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if len(parents) != 1 || mustHTTPRouteSectionName(t, route) != l4MTLSGatewaySectN {
		t.Fatalf("protected HTTPRoute must be Entry-only, got %v", parents)
	}
}

func TestReconcileSharedRouteDirectMode(t *testing.T) {
	s := testScheme(t)
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-demo-web", Namespace: "demo-shared", UID: "uid-2"},
		Spec:       srrv1alpha1.SharedRouteRegistrySpec{RouteMode: srrv1alpha1.RouteModeDirect},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(srr).Build()
	res, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr)
	if err != nil {
		t.Fatalf("ReconcileSharedRoute direct: %v", err)
	}
	if res.Status != metav1.ConditionTrue || res.Reason != ReasonDirectMode {
		t.Fatalf("direct result = %+v", res)
	}
}

func TestApplyHTTPRouteMaterializesTimeouts(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-demo-timeout", Namespace: "demo-shared", UID: "uid-timeout"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"timeout.shared.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-timeout"}, route); err != nil {
		t.Fatalf("get route: %v", err)
	}

	rule := mustHTTPRouteFirstRule(t, route)
	timeouts, ok := rule["timeouts"].(map[string]any)
	if !ok {
		t.Fatalf("timeouts type=%T, want map[string]any", rule["timeouts"])
	}
	if got := timeouts["backendRequest"]; got != "600s" {
		t.Fatalf("timeouts.backendRequest=%v, want 600s", got)
	}
	if got := timeouts["request"]; got != "600s" {
		t.Fatalf("timeouts.request=%v, want 600s", got)
	}
	mustHTTPRouteRemovesCallerJWTHeader(t, rule)
}

func mustHTTPRouteRemovesCallerJWTHeader(t *testing.T, rule map[string]any) {
	t.Helper()
	filters, ok := rule["filters"].([]any)
	if !ok || len(filters) == 0 {
		t.Fatalf("filters = %#v, want RequestHeaderModifier remove %q", rule["filters"], callerjwt.CallerJWTHeaderName)
	}
	found := false
	for _, f := range filters {
		fm, ok := f.(map[string]any)
		if !ok || fm["type"] != "RequestHeaderModifier" {
			continue
		}
		mod, ok := fm["requestHeaderModifier"].(map[string]any)
		if !ok {
			continue
		}
		remove, ok := mod["remove"].([]any)
		if !ok {
			continue
		}
		for _, h := range remove {
			if h == callerjwt.CallerJWTHeaderName {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("filters = %#v, want remove %q", filters, callerjwt.CallerJWTHeaderName)
	}
}

func TestApplyHTTPRouteProbeFailureStillWritesTimeouts(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-demo-probe-fail", Namespace: "demo-shared", UID: "uid-probe-fail"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"probe-fail.shared.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	existingRoute := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":      "shared-demo-probe-fail",
			"namespace": "demo-shared",
		},
		"spec": map[string]any{
			"rules": []any{
				map[string]any{
					"timeouts": map[string]any{
						"request": int64(12345), // malformed on purpose: triggers probe failure
					},
				},
			},
		},
	}}
	existingRoute.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr, existingRoute)...).Build()

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-probe-fail"}, route); err != nil {
		t.Fatalf("get route: %v", err)
	}
	rule := mustHTTPRouteFirstRule(t, route)
	timeouts, ok := rule["timeouts"].(map[string]any)
	if !ok {
		t.Fatalf("timeouts type=%T, want map[string]any", rule["timeouts"])
	}
	if got := timeouts["request"]; got != "600s" {
		t.Fatalf("timeouts.request=%v, want 600s", got)
	}
}

func TestApplyHTTPRouteDiffOnlyTimeouts(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-demo-diff-timeout", Namespace: "demo-shared", UID: "uid-diff-timeout"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"diff-timeout.shared.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	existingRoute := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":      "shared-demo-diff-timeout",
			"namespace": "demo-shared",
			"labels": map[string]any{
				ManagedByLabel: ManagedByValue,
				InstanceLabel:  "shared-demo-diff-timeout",
			},
		},
		"spec": map[string]any{
			"parentRefs": []any{
				map[string]any{
					"group":       "gateway.networking.k8s.io",
					"kind":        "Gateway",
					"namespace":   "os-gateway",
					"name":        "app-gateway",
					"sectionName": "http",
				},
			},
			"hostnames": []any{"diff-timeout.shared.olares.com"},
			"rules": []any{
				map[string]any{
					"matches": []any{
						map[string]any{
							"path": map[string]any{"type": "PathPrefix", "value": "/"},
						},
					},
					"backendRefs": []any{
						map[string]any{
							"group":     "",
							"kind":      "Service",
							"name":      "demo-svc",
							"namespace": "demo-shared",
							"port":      int64(8080),
							"weight":    int64(1),
						},
					},
				},
			},
		},
	}}
	existingRoute.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr, existingRoute)...).Build()

	before := &unstructured.Unstructured{}
	before.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-diff-timeout"}, before); err != nil {
		t.Fatalf("get before route: %v", err)
	}
	beforeRule := mustHTTPRouteFirstRule(t, before)
	beforeMatches := beforeRule["matches"]
	beforeBackendRefs := beforeRule["backendRefs"]

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	after := &unstructured.Unstructured{}
	after.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-demo-diff-timeout"}, after); err != nil {
		t.Fatalf("get after route: %v", err)
	}
	afterRule := mustHTTPRouteFirstRule(t, after)
	if !reflect.DeepEqual(beforeMatches, afterRule["matches"]) {
		t.Fatalf("matches changed after timeout materialization")
	}
	if !reflect.DeepEqual(beforeBackendRefs, afterRule["backendRefs"]) {
		t.Fatalf("backendRefs changed after timeout materialization")
	}
	timeouts, ok := afterRule["timeouts"].(map[string]any)
	if !ok {
		t.Fatalf("timeouts type=%T, want map[string]any", afterRule["timeouts"])
	}
	if got := timeouts["request"]; got != "600s" {
		t.Fatalf("timeouts.request=%v, want 600s", got)
	}
}

func mustRouteRequestTimeout(t *testing.T, route *unstructured.Unstructured) string {
	t.Helper()
	rule := mustHTTPRouteFirstRule(t, route)
	timeouts, ok := rule["timeouts"].(map[string]any)
	if !ok {
		t.Fatalf("timeouts type=%T, want map[string]any", rule["timeouts"])
	}
	raw, ok := timeouts["request"].(string)
	if !ok {
		t.Fatalf("timeouts.request type=%T, want string", timeouts["request"])
	}
	return raw
}

func TestProbePreservesExternalFloorAcrossReconcile(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-probe-floor", Namespace: "demo-shared", UID: "uid-probe-floor"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"floor.shared.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	existingRoute := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":      "shared-probe-floor",
			"namespace": "demo-shared",
		},
		"spec": map[string]any{
			"parentRefs": []any{
				map[string]any{
					"group":       "gateway.networking.k8s.io",
					"kind":        "Gateway",
					"namespace":   "os-gateway",
					"name":        "app-gateway",
					"sectionName": "http",
				},
			},
			"hostnames": []any{"floor.shared.olares.com"},
			"rules": []any{
				map[string]any{
					"matches": []any{
						map[string]any{
							"path": map[string]any{"type": "PathPrefix", "value": "/"},
						},
					},
					"backendRefs": []any{
						map[string]any{
							"group":     "",
							"kind":      "Service",
							"name":      "demo-svc",
							"namespace": "demo-shared",
							"port":      int64(8080),
							"weight":    int64(1),
						},
					},
					"timeouts": map[string]any{
						"backendRequest": "1800s",
						"request":        "1800s",
					},
				},
			},
		},
	}}
	existingRoute.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr, existingRoute)...).Build()

	for i := 0; i < 2; i++ {
		if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
			t.Fatalf("ReconcileSharedRoute run=%d: %v", i+1, err)
		}
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-probe-floor"}, route); err != nil {
		t.Fatalf("get route: %v", err)
	}
	if got := mustRouteRequestTimeout(t, route); got != "1800s" {
		t.Fatalf("timeouts.request=%s, want 1800s", got)
	}
	if got := route.GetAnnotations()[TimeoutFloorAnnotation]; got != "1800s" {
		t.Fatalf("annotation %s=%q, want 1800s", TimeoutFloorAnnotation, got)
	}
}

func TestProbeBTPParseErrorKeepsRouteFloor(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-btp-parse", Namespace: "demo-shared", UID: "uid-btp-parse"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"btp.shared.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	existingRoute := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":      "shared-btp-parse",
			"namespace": "demo-shared",
		},
		"spec": map[string]any{
			"parentRefs": []any{
				map[string]any{
					"group":       "gateway.networking.k8s.io",
					"kind":        "Gateway",
					"namespace":   "os-gateway",
					"name":        "app-gateway",
					"sectionName": "http",
				},
			},
			"hostnames": []any{"btp.shared.olares.com"},
			"rules": []any{
				map[string]any{
					"matches": []any{
						map[string]any{
							"path": map[string]any{"type": "PathPrefix", "value": "/"},
						},
					},
					"backendRefs": []any{
						map[string]any{
							"group":     "",
							"kind":      "Service",
							"name":      "demo-svc",
							"namespace": "demo-shared",
							"port":      int64(8080),
							"weight":    int64(1),
						},
					},
					"timeouts": map[string]any{
						"backendRequest": "1800s",
						"request":        "1800s",
					},
				},
			},
		},
	}}
	existingRoute.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	btp := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.envoyproxy.io/v1alpha1",
		"kind":       "BackendTrafficPolicy",
		"metadata": map[string]any{
			"name":      "btp-shared-btp-parse",
			"namespace": "demo-shared",
		},
		"spec": map[string]any{
			"targetRef": map[string]any{
				"group": "gateway.networking.k8s.io",
				"kind":  "HTTPRoute",
				"name":  "shared-btp-parse",
			},
			"timeout": map[string]any{
				"http": map[string]any{
					"requestTimeout": "bad",
				},
			},
		},
	}}
	btp.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.envoyproxy.io", Version: "v1alpha1", Kind: "BackendTrafficPolicy"})
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr, existingRoute, btp)...).Build()

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-btp-parse"}, route); err != nil {
		t.Fatalf("get route: %v", err)
	}
	if got := mustRouteRequestTimeout(t, route); got != "1800s" {
		t.Fatalf("timeouts.request=%s, want 1800s", got)
	}
}

func TestEffectiveRespectsAnnotationWhenManaged(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-annotation-floor", Namespace: "demo-shared", UID: "uid-annotation-floor"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"annotation.shared.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	existingRoute := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":      "shared-annotation-floor",
			"namespace": "demo-shared",
			"labels": map[string]any{
				ManagedByLabel: ManagedByValue,
				InstanceLabel:  "shared-annotation-floor",
			},
			"annotations": map[string]any{
				TimeoutFloorAnnotation: "1800s",
			},
		},
		"spec": map[string]any{
			"parentRefs": []any{
				map[string]any{
					"group":       "gateway.networking.k8s.io",
					"kind":        "Gateway",
					"namespace":   "os-gateway",
					"name":        "app-gateway",
					"sectionName": "http",
				},
			},
			"hostnames": []any{"annotation.shared.olares.com"},
			"rules": []any{
				map[string]any{
					"matches": []any{
						map[string]any{
							"path": map[string]any{"type": "PathPrefix", "value": "/"},
						},
					},
					"backendRefs": []any{
						map[string]any{
							"group":     "",
							"kind":      "Service",
							"name":      "demo-svc",
							"namespace": "demo-shared",
							"port":      int64(8080),
							"weight":    int64(1),
						},
					},
					"timeouts": map[string]any{
						"backendRequest": "600s",
						"request":        "600s",
					},
				},
			},
		},
	}}
	existingRoute.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr, existingRoute)...).Build()

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-annotation-floor"}, route); err != nil {
		t.Fatalf("get route: %v", err)
	}
	if got := mustRouteRequestTimeout(t, route); got != "1800s" {
		t.Fatalf("timeouts.request=%s, want 1800s", got)
	}
}

func TestApplyHTTPRoutePersistsFloorAnnotationWhenSpecUnchanged(t *testing.T) {
	s := testScheme(t)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-svc", Namespace: "demo-shared"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-spec-unchanged", Namespace: "demo-shared", UID: "uid-spec-unchanged"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassShared,
			HostPatterns:  []string{"spec-unchanged.shared.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "demo-svc", Port: 8080},
		},
	}
	existingRoute := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":      "shared-spec-unchanged",
			"namespace": "demo-shared",
		},
		"spec": map[string]any{
			"parentRefs": []any{
				map[string]any{
					"group":       "gateway.networking.k8s.io",
					"kind":        "Gateway",
					"namespace":   "os-gateway",
					"name":        "app-gateway",
					"sectionName": "http",
				},
			},
			"hostnames": []any{"spec-unchanged.shared.olares.com"},
			"rules": []any{
				map[string]any{
					"matches": []any{
						map[string]any{
							"path": map[string]any{"type": "PathPrefix", "value": "/"},
						},
					},
					"backendRefs": []any{
						map[string]any{
							"group":     "",
							"kind":      "Service",
							"name":      "demo-svc",
							"namespace": "demo-shared",
							"port":      int64(8080),
							"weight":    int64(1),
						},
					},
					"timeouts": map[string]any{
						"backendRequest": "1800s",
						"request":        "1800s",
					},
				},
			},
		},
	}}
	existingRoute.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(meshedServiceObjects(svc, srr, existingRoute)...).Build()

	if _, err := reconcileRouteFixture(context.Background(), c, GatewayRef{}, srr); err != nil {
		t.Fatalf("ReconcileSharedRoute: %v", err)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: "demo-shared", Name: "shared-spec-unchanged"}, route); err != nil {
		t.Fatalf("get route: %v", err)
	}
	if got := route.GetLabels()[ManagedByLabel]; got != ManagedByValue {
		t.Fatalf("managed-by label=%q, want %q", got, ManagedByValue)
	}
	if got := route.GetLabels()[InstanceLabel]; got != "shared-spec-unchanged" {
		t.Fatalf("instance label=%q, want shared-spec-unchanged", got)
	}
	if got := route.GetAnnotations()[TimeoutFloorAnnotation]; got != "1800s" {
		t.Fatalf("annotation %s=%q, want 1800s", TimeoutFloorAnnotation, got)
	}
	if got := mustRouteRequestTimeout(t, route); got != "1800s" {
		t.Fatalf("timeouts.request=%s, want 1800s", got)
	}
}

func TestReconcileSharedRouteWithdrawsUnverifiedBackendAndRecovers(t *testing.T) {
	ctx := context.Background()
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "web-alice"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "web-app", Namespace: svc.Namespace, UID: "web-registry"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:    srrv1alpha1.RouteModeGateway,
			HostPatterns: []string{"web.example.com"},
			Upstream:     srrv1alpha1.UpstreamRef{ServiceName: svc.Name, Port: 8080},
		},
	}
	objects := meshedServiceObjects(svc, srr)
	slice := objects[2].(*discoveryv1.EndpointSlice)
	slice.Endpoints[0].Conditions.Ready = ptr.To(false)
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(objects...).Build()
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	assertRoute := func(present bool) {
		t.Helper()
		result, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
		if err != nil {
			t.Fatal(err)
		}
		err = c.Get(ctx, client.ObjectKeyFromObject(srr), route)
		if present {
			if result.HTTPRouteName != srr.Name || err != nil {
				t.Fatalf("ready mesh backend did not publish the route: %+v, %v", result, err)
			}
		} else if result.Reason != ReasonAwaitingDataPlane || !apierrors.IsNotFound(err) {
			t.Fatalf("unverified mesh backend must not have a route: %+v, %v", result, err)
		}
	}
	assertRoute(false)
	if err := c.Get(ctx, client.ObjectKeyFromObject(slice), slice); err != nil {
		t.Fatal(err)
	}
	slice.Endpoints[0].Conditions.Ready = ptr.To(true)
	if err := c.Update(ctx, slice); err != nil {
		t.Fatal(err)
	}
	assertRoute(true)
	slice.Endpoints[0].Addresses = []string{"10.0.1.9"}
	if err := c.Update(ctx, slice); err != nil {
		t.Fatal(err)
	}
	assertRoute(false)
}

func TestExtAuthRouteWaitsForBothAutheliaMeshHops(t *testing.T) {
	ctx := context.Background()
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "user-space-alice", Name: "edge-desktop"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Namespace: svc.Namespace, Name: "desktop", UID: "desktop-registry",
			Annotations: map[string]string{gateway.AnnotationExtAuthUser: "alice"}},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode: srrv1alpha1.RouteModeGateway, EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns: []string{"desktop.alice.example.com"},
			Upstream:     srrv1alpha1.UpstreamRef{ServiceName: svc.Name, Port: 80},
		},
	}
	for _, namespace := range []string{"user-system-alice", "os-framework"} {
		t.Run(namespace, func(t *testing.T) {
			c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(meshedServiceObjects(svc, srr)...).Build()
			assertReconciled := func(ready bool) {
				t.Helper()
				result, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
				if err != nil {
					t.Fatal(err)
				}
				route := &unstructured.Unstructured{}
				route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
				err = c.Get(ctx, client.ObjectKeyFromObject(srr), route)
				if ready && (result.HTTPRouteName != srr.Name || err != nil) {
					t.Fatalf("route did not recover: %+v, %v", result, err)
				}
				if !ready && (result.Reason != ReasonAwaitingDataPlane || !apierrors.IsNotFound(err)) {
					t.Fatalf("route did not fail closed: %+v, %v", result, err)
				}
			}
			assertReconciled(true)
			var pod corev1.Pod
			if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: AutheliaBackendServiceName}, &pod); err != nil {
				t.Fatal(err)
			}
			pod.Status.ContainerStatuses[0].Ready = false
			if err := c.Status().Update(ctx, &pod); err != nil {
				t.Fatal(err)
			}
			assertReconciled(false)
			pod.Status.ContainerStatuses[0].Ready = true
			if err := c.Status().Update(ctx, &pod); err != nil {
				t.Fatal(err)
			}
			assertReconciled(true)
		})
	}
}

func TestNativeInstallWithdrawsProtectedEntranceWithoutRecreatingTenantProxy(t *testing.T) {
	ctx := t.Context()
	srr := desktopEntrance()
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: srr.Namespace, Name: srr.Spec.Upstream.ServiceName}, Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}}}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(meshedServiceObjects(svc, srr)...).Build()
	result, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
	if err != nil || result.HTTPRouteName == "" {
		t.Fatalf("legacy entrance: %+v %v", result, err)
	}
	alias := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: srr.Namespace, Name: "authelia-backend-svc"}, Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: "authelia-backend.os-framework.svc.cluster.local"}}
	if err := c.Create(ctx, alias); err != nil {
		t.Fatal(err)
	}
	// Even a leftover, ready legacy proxy must not be used by a native install.
	result, err = reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
	if err != nil || result.Reason != ReasonAwaitingDataPlane || result.HTTPRouteName != "" {
		t.Fatalf("native entrance: %+v %v", result, err)
	}
	for _, obj := range []*unstructured.Unstructured{l4AuthzRoute(srr), entryPatchObject(GatewayRef{}, client.ObjectKeyFromObject(srr))} {
		if err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj); !apierrors.IsNotFound(err) {
			t.Fatalf("found stale %s: %v", obj.GetKind(), err)
		}
	}
	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(securityPolicyGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: srr.Namespace, Name: securityPolicyName(srr)}, policy); err != nil {
		t.Fatal(err)
	}
	failOpen, found, err := unstructured.NestedBool(policy.Object, "spec", "extAuth", "failOpen")
	if err != nil || !found || failOpen {
		t.Fatal("route withdrawal removed the fail-closed authorization policy")
	}
	grant := &unstructured.Unstructured{}
	grant.SetGroupVersionKind(referenceGrantGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: autheliaNSForSRR(srr), Name: autheliaReferenceGrantName(srr)}, grant); !apierrors.IsNotFound(err) {
		t.Fatalf("native entrance retained a tenant proxy grant: %v", err)
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(ctx, client.ObjectKey{Namespace: srr.Namespace, Name: httpRouteName(srr)}, route); !apierrors.IsNotFound(err) {
		t.Fatalf("protected route survived withdrawal: %v", err)
	}
}

func TestL4AuthzUsesRegisteredAuthorityAndWithdrawsOnConflict(t *testing.T) {
	ctx := context.Background()
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "portal-ns", Name: "web"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}},
	}
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Namespace: svc.Namespace, Name: "web", UID: "portal-registry",
			Annotations: map[string]string{gateway.AnnotationExtAuthUser: "alice"}},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode: srrv1alpha1.RouteModeGateway, EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns: []string{"console.example.net"}, Upstream: srrv1alpha1.UpstreamRef{ServiceName: svc.Name, Port: 80},
		},
	}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(meshedServiceObjects(svc, srr)...).Build()
	check := l4AuthzRoute(srr)
	if _, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(check), check); err != nil {
		t.Fatal(err)
	}
	hosts, _, err := unstructured.NestedStringSlice(check.Object, "spec", "hostnames")
	if err != nil || !reflect.DeepEqual(hosts, []string{"console.example.net"}) || mustHTTPRouteSectionName(t, check) != l4AuthzSection {
		t.Fatalf("authorization route is not isolated and host-bound: %v %v", hosts, err)
	}
	rules, _, _ := unstructured.NestedSlice(check.Object, "spec", "rules")
	rule := rules[0].(map[string]any)
	backend := rule["backendRefs"].([]any)[0].(map[string]any)
	if backend["namespace"] != "user-system-alice" || backend["name"] != "authelia-backend" || backend["port"] != int64(9091) {
		t.Fatalf("backend did not use the trusted entrance owner: %v", backend)
	}
	competing := srr.DeepCopy()
	competing.ObjectMeta = metav1.ObjectMeta{Namespace: "other", Name: srr.Name, UID: "different-registry",
		Annotations: map[string]string{gateway.AnnotationExtAuthUser: "bob"}}
	if err := c.Create(ctx, competing); err != nil {
		t.Fatal(err)
	}
	result, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
	if err != nil || result.Reason != ReasonAwaitingDataPlane {
		t.Fatalf("authority conflict did not fail closed: %+v %v", result, err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(check), check); !apierrors.IsNotFound(err) {
		t.Fatalf("conflicting authorization route is still present: %v", err)
	}
}

func autheliaMeshServiceObjects(userNamespace string) []client.Object {
	var objects []client.Object
	for _, namespace := range []string{userNamespace, "os-framework"} {
		service := &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: AutheliaBackendServiceName},
			Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, Selector: map[string]string{"app": "authelia-backend"}, Ports: []corev1.ServicePort{{Port: AutheliaBackendPort, TargetPort: intstr.FromInt32(AutheliaBackendPort), Protocol: corev1.ProtocolTCP}}},
		}
		if namespace == userNamespace {
			service.Spec.Selector["app"] = "systemserver"
		}
		objects = append(objects, meshedServiceObjects(service)...)
	}
	return objects
}

func meshedServiceObjects(svc *corev1.Service, extras ...client.Object) []client.Object {
	if svc.UID == "" {
		svc.UID = types.UID(svc.Name + "-service")
	}
	if len(svc.Spec.Selector) == 0 {
		svc.Spec.Selector = map[string]string{"app": svc.Name}
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: svc.Namespace, Name: svc.Name, UID: types.UID(svc.Name + "-pod"),
			Labels: maps.Clone(svc.Spec.Selector), Annotations: map[string]string{mesh.LinkerdDefaultInboundPolicyAnnotation: mesh.InboundPolicyClusterAuthenticated},
		},
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{{Name: "linkerd-init"}},
			Containers: []corev1.Container{{Name: mesh.LinkerdProxyContainer,
				Env: []corev1.EnvVar{{Name: mesh.LinkerdProxyInboundPolicyEnv, Value: mesh.InboundPolicyClusterAuthenticated}}}},
		},
		Status: corev1.PodStatus{PodIP: "10.0.1.2", ContainerStatuses: []corev1.ContainerStatus{{Name: mesh.LinkerdProxyContainer, Ready: true}}},
	}
	pod.Labels["linkerd.io/control-plane-ns"] = mesh.LinkerdNamespace
	var endpointPorts []discoveryv1.EndpointPort
	for _, port := range svc.Spec.Ports {
		target := port.Port
		if port.TargetPort.IntVal > 0 {
			target = port.TargetPort.IntVal
		}
		endpointPorts = append(endpointPorts, discoveryv1.EndpointPort{Name: ptr.To(port.Name), Port: ptr.To(target)})
	}
	slice := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{Namespace: svc.Namespace, Name: svc.Name,
			Labels:          map[string]string{discoveryv1.LabelServiceName: svc.Name},
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(svc, corev1.SchemeGroupVersion.WithKind("Service"))}},
		Ports: endpointPorts,
		Endpoints: []discoveryv1.Endpoint{{
			TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: pod.Namespace, Name: pod.Name, UID: pod.UID},
			Addresses: []string{pod.Status.PodIP}, Conditions: discoveryv1.EndpointConditions{Ready: ptr.To(true)},
		}},
	}
	objects := append([]client.Object{svc, pod, slice}, extras...)
	for _, extra := range extras {
		if srr, ok := extra.(*srrv1alpha1.SharedRouteRegistry); ok && isApplicationSRR(srr) && srrAuthMode(srr) != gateway.AuthModeNone {
			objects = append(objects, autheliaMeshServiceObjects(autheliaNSForSRR(srr))...)
			break
		}
	}
	return objects
}
