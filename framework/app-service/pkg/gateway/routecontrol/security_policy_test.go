package routecontrol

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

func testSchemeWithSecurityPolicy(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := testScheme(t)
	eg := schema.GroupVersion{Group: "gateway.envoyproxy.io", Version: "v1alpha1"}
	s.AddKnownTypeWithName(eg.WithKind("SecurityPolicy"), &unstructured.Unstructured{})
	s.AddKnownTypeWithName(eg.WithKind("SecurityPolicyList"), &unstructured.UnstructuredList{})
	rg := schema.GroupVersion{Group: "gateway.networking.k8s.io", Version: "v1beta1"}
	s.AddKnownTypeWithName(rg.WithKind("ReferenceGrant"), &unstructured.Unstructured{})
	s.AddKnownTypeWithName(rg.WithKind("ReferenceGrantList"), &unstructured.UnstructuredList{})
	return s
}

func TestDesiredSharedRouteSecurityPolicyJWTAuthn(t *testing.T) {
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-shared", Namespace: "demo-shared"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			HostPatterns: []string{"*.shared.olares.com"},
			Upstream:     srrv1alpha1.UpstreamRef{ServiceName: "api"},
		},
	}
	spec := SecurityPolicySpecForTest(srr)
	meta := SecurityPolicyObjectMetaForTest(srr)

	if meta.Name != "demo-shared-jwt-authn" {
		t.Fatalf("name = %q, want demo-shared-jwt-authn", meta.Name)
	}
	if meta.Namespace != "demo-shared" {
		t.Fatalf("namespace = %q, want demo-shared", meta.Namespace)
	}

	targetRef, ok := spec["targetRef"].(map[string]any)
	if !ok {
		t.Fatalf("targetRef type = %T", spec["targetRef"])
	}
	if targetRef["kind"] != "HTTPRoute" || targetRef["name"] != "demo-shared" {
		t.Fatalf("targetRef = %#v", targetRef)
	}

	jwt, ok := spec["jwt"].(map[string]any)
	if !ok {
		t.Fatalf("jwt type = %T", spec["jwt"])
	}
	providers, ok := jwt["providers"].([]any)
	if !ok || len(providers) != 1 {
		t.Fatalf("providers = %#v", jwt["providers"])
	}
	provider, ok := providers[0].(map[string]any)
	if !ok {
		t.Fatalf("provider type = %T", providers[0])
	}
	if provider["issuer"] != CallerJWTIssuer {
		t.Fatalf("issuer = %v", provider["issuer"])
	}
	audiences, ok := provider["audiences"].([]any)
	if !ok || len(audiences) != 1 || audiences[0] != CallerJWTAudience {
		t.Fatalf("audiences = %#v", provider["audiences"])
	}

	claimToHeaders, ok := provider["claimToHeaders"].([]any)
	if !ok || len(claimToHeaders) != 3 {
		t.Fatalf("claimToHeaders = %#v", provider["claimToHeaders"])
	}
	claimMap := claimToHeaders[0].(map[string]any)
	if claimMap["claim"] != CallerJWTViewerClaim || claimMap["header"] != CallerJWTViewerHeader {
		t.Fatalf("claimToHeaders[0] = %#v", claimMap)
	}
	// The verified viewer is written to X-CALLER-USER after JWT authn.
	// Client-supplied X-BFL-USER is stripped on the gateway and not rewritten.
	if claimMap["header"] != "X-CALLER-USER" {
		t.Fatalf("viewer header must be X-CALLER-USER, got %#v", claimMap["header"])
	}
	appidMap := claimToHeaders[1].(map[string]any)
	if appidMap["claim"] != CallerJWTAppidClaim || appidMap["header"] != CallerJWTAppidHeader {
		t.Fatalf("claimToHeaders[1] = %#v", appidMap)
	}
	if appidMap["header"] != "X-Caller-Appid" {
		t.Fatalf("shared appid claim must map to X-Caller-Appid, got %#v", appidMap["header"])
	}
	clientMap := claimToHeaders[2].(map[string]any)
	if clientMap["claim"] != CallerJWTClientAppidClaim || clientMap["header"] != CallerJWTClientAppidHeader {
		t.Fatalf("claimToHeaders[2] = %#v", clientMap)
	}
	if clientMap["header"] != "X-Caller-Appid" {
		t.Fatalf("ordinary client appid claim must map to X-Caller-Appid, got %#v", clientMap["header"])
	}
	if CallerJWTAppidHeader != CallerJWTClientAppidHeader {
		t.Fatalf("shared and ordinary appid headers must be unified, got %q vs %q", CallerJWTAppidHeader, CallerJWTClientAppidHeader)
	}
	// Three mappings stay configured; a given token carries the claims for its caller type.
	if CallerJWTViewerClaim != callerjwt.ClaimViewer ||
		CallerJWTAppidClaim != callerjwt.ClaimAppid ||
		CallerJWTClientAppidClaim != callerjwt.ClaimClientAppid {
		t.Fatalf("SecurityPolicy claim paths must alias callerjwt nested claim constants")
	}

	extractFrom, ok := provider["extractFrom"].(map[string]any)
	if !ok {
		t.Fatalf("extractFrom type = %T", provider["extractFrom"])
	}
	headers, ok := extractFrom["headers"].([]any)
	if !ok || len(headers) != 1 {
		t.Fatalf("extractFrom.headers = %#v", extractFrom["headers"])
	}
	hdr := headers[0].(map[string]any)
	if hdr["name"] != callerjwt.CallerJWTHeaderName {
		t.Fatalf("extractFrom header = %#v, want name %q", hdr, callerjwt.CallerJWTHeaderName)
	}
	if _, hasPrefix := hdr["valuePrefix"]; hasPrefix {
		t.Fatalf("caller JWT header must be bare JWT without valuePrefix, got %#v", hdr)
	}

	remoteJWKS, ok := provider["remoteJWKS"].(map[string]any)
	if !ok {
		t.Fatalf("remoteJWKS type = %T", provider["remoteJWKS"])
	}
	if remoteJWKS["uri"] != CallerJWTJWKSURI {
		t.Fatalf("remoteJWKS.uri = %v", remoteJWKS["uri"])
	}
	backendRefs, ok := remoteJWKS["backendRefs"].([]any)
	if !ok || len(backendRefs) != 1 {
		t.Fatalf("remoteJWKS.backendRefs = %#v", remoteJWKS["backendRefs"])
	}
	backend := backendRefs[0].(map[string]any)
	if backend["name"] != CallerJWTJWKSServiceName || backend["namespace"] != CallerJWTJWKSServiceNamespace {
		t.Fatalf("backendRef = %#v", backend)
	}
}

func TestIssuedJWTSatisfiesClaimToHeaderPaths(t *testing.T) {
	ring, err := callerjwt.NewKeyRingForTest(false)
	if err != nil {
		t.Fatalf("NewKeyRingForTest: %v", err)
	}
	issuer, err := callerjwt.NewIssuer(ring)
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}

	cases := []struct {
		name   string
		req    callerjwt.IssueRequest
		header string
		claim  string
		want   string
	}{
		{
			name:   "X-Caller-Appid-from-shared-appid",
			req:    callerjwt.IssueRequest{Namespace: "router-shared", ServiceAccountName: "router", AppRef: "router", Appid: "f3395cd5"},
			header: CallerJWTAppidHeader,
			claim:  CallerJWTAppidClaim,
			want:   "f3395cd5",
		},
		{
			name:   "X-CALLER-USER",
			req:    callerjwt.IssueRequest{Namespace: "ns", ServiceAccountName: "sa", AppRef: "demo", Viewer: "alice", ClientAppid: "6bf98da2"},
			header: CallerJWTViewerHeader,
			claim:  CallerJWTViewerClaim,
			want:   "alice",
		},
		{
			name:   "X-Caller-Appid-from-clientAppid",
			req:    callerjwt.IssueRequest{Namespace: "ns", ServiceAccountName: "sa", AppRef: "demo", Viewer: "alice", ClientAppid: "6bf98da2"},
			header: CallerJWTClientAppidHeader,
			claim:  CallerJWTClientAppidClaim,
			want:   "6bf98da2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token, err := issuer.Issue(tc.req)
			if err != nil {
				t.Fatalf("Issue: %v", err)
			}
			got := walkJWTClaimPath(t, token, tc.claim)
			if got != tc.want {
				t.Fatalf("header %s claim %s = %q, want %q", tc.header, tc.claim, got, tc.want)
			}
		})
	}
}

func walkJWTClaimPath(t *testing.T, token, claimPath string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		t.Fatalf("token parts = %d", len(parts))
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	cur := any(payload)
	for _, part := range strings.Split(claimPath, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("path %q: not object before %q", claimPath, part)
		}
		next, ok := obj[part]
		if !ok {
			t.Fatalf("path %q: missing %q", claimPath, part)
		}
		cur = next
	}
	got, ok := cur.(string)
	if !ok {
		t.Fatalf("path %q: got %#v", claimPath, cur)
	}
	return got
}

func TestDesiredApplicationExtAuthSecurityPolicy(t *testing.T) {
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-blog-web",
			Namespace: "blog-alice",
			UID:       "blog-entrance",
			Annotations: map[string]string{
				"gateway.olares.io/extauth-user": "alice",
			},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns:  []string{"blog.example.net"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "web"},
		},
	}
	meta := ApplicationExtAuthSecurityPolicyMetaForTest(srr)
	if meta.Name != "app-blog-web-extauth" {
		t.Fatalf("name = %q, want app-blog-web-extauth", meta.Name)
	}
	spec := ApplicationExtAuthSecurityPolicySpecForTest(srr)
	if spec == nil {
		t.Fatal("expected ExtAuth policy")
	}
	if _, hasJWT := spec["jwt"]; hasJWT {
		t.Fatal("application policy must not use JWT")
	}
	ext, ok := spec["extAuth"].(map[string]any)
	if !ok {
		t.Fatalf("extAuth missing: %#v", spec)
	}
	if ext["failOpen"] != false {
		t.Fatalf("failOpen = %#v", ext["failOpen"])
	}
	httpCfg, ok := ext["http"].(map[string]any)
	if !ok || httpCfg["pathOverride"] != "/api/verify/tenants/alice" || httpCfg["tenantContext"] != nil || httpCfg["path"] != nil {
		t.Fatalf("http = %#v", ext["http"])
	}
	backends, ok := httpCfg["backendRefs"].([]any)
	if !ok || len(backends) != 1 {
		t.Fatalf("backendRefs = %#v", httpCfg["backendRefs"])
	}
	be := backends[0].(map[string]any)
	if be["name"] != "authelia-backend" || be["namespace"] != autheliaNSForSRR(srr) {
		t.Fatalf("backend = %#v", be)
	}
	if be["port"] != int64(9091) {
		t.Fatalf("port = %#v", be["port"])
	}
}

func TestApplyDesktopExtAuthMigratesExistingPolicy(t *testing.T) {
	ctx := t.Context()
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name: "sys-desktop", Namespace: "user-space-alice", UID: "desktop-entrance",
			Labels: map[string]string{
				ManagedByLabel: ManagedByValue, InstanceLabel: gateway.SystemPlaneInstance,
				gateway.LabelSystemPlane: gateway.LabelSystemPlaneValue,
			},
			Annotations: map[string]string{gateway.AnnotationExtAuthUser: "alice"},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{EntranceClass: srrv1alpha1.EntranceClassApplication},
	}
	existing := desiredApplicationExtAuthSecurityPolicy(srr, autheliaNSForSRR(srr))
	existing.SetUID("existing-policy")
	if err := unstructured.SetNestedField(existing.Object, "alice", "spec", "extAuth", "http", "tenantContext"); err != nil {
		t.Fatal(err)
	}
	unstructured.RemoveNestedField(existing.Object, "spec", "extAuth", "http", "pathOverride")
	if err := unstructured.SetNestedField(existing.Object, "/api/verify", "spec", "extAuth", "http", "path"); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(existing).Build()
	if err := applySecurityPolicy(ctx, c, srr); err != nil {
		t.Fatal(err)
	}
	got := existing.DeepCopy()
	if err := c.Get(ctx, types.NamespacedName{Namespace: existing.GetNamespace(), Name: existing.GetName()}, got); err != nil {
		t.Fatal(err)
	}
	path, found, err := unstructured.NestedString(got.Object, "spec", "extAuth", "http", "pathOverride")
	if err != nil || !found || path != "/api/verify/tenants/alice" || got.GetUID() != existing.GetUID() {
		t.Fatalf("existing policy did not get the tenant-bound path: %q, found=%v, err=%v", path, found, err)
	}
	if _, found, _ := unstructured.NestedFieldNoCopy(got.Object, "spec", "extAuth", "http", "tenantContext"); found {
		t.Fatal("legacy tenantContext remains on the policy")
	}
	if _, found, _ := unstructured.NestedFieldNoCopy(got.Object, "spec", "extAuth", "http", "path"); found {
		t.Fatal("legacy path prefix remains alongside the override")
	}
	if failOpen, found, _ := unstructured.NestedBool(got.Object, "spec", "extAuth", "failOpen"); !found || failOpen {
		t.Fatal("Desktop authorization must stay fail-closed")
	}
	headers, _, err := unstructured.NestedStringSlice(got.Object, "spec", "extAuth", "headersToExtAuth")
	if slices.Contains(headers, "x-bfl-user") {
		t.Fatal("Desktop authorization must bind the tenant independently of request headers")
	}
	for _, header := range []string{"accept", "cookie", "x-original-url", "x-original-method"} {
		if err != nil || !slices.Contains(headers, header) {
			t.Fatalf("Desktop authorization is missing header %q: %v", header, err)
		}
	}
	backends, _, _ := unstructured.NestedSlice(got.Object, "spec", "extAuth", "http", "backendRefs")
	if len(backends) != 1 || backends[0].(map[string]any)["namespace"] != "user-system-alice" {
		t.Fatalf("Desktop authorization must use the tenant backend: %v", backends)
	}
	if backends[0].(map[string]any)["weight"] != int64(1) {
		t.Fatalf("authorization policy must explicitly set the API default backend weight: %v", backends)
	}
	version := got.GetResourceVersion()
	if err := applySecurityPolicy(ctx, c, srr); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, types.NamespacedName{Namespace: got.GetNamespace(), Name: got.GetName()}, got); err != nil {
		t.Fatal(err)
	}
	if got.GetResourceVersion() != version {
		t.Fatal("reconciling the defaulted authorization policy should not rewrite it")
	}
}

func TestAuthorizationPolicyRequiresLiteralTenant(t *testing.T) {
	for _, owner := range []string{"alice", "bob", "", "-bad", "%REQ(:AUTHORITY)%"} {
		srr := desktopEntrance()
		srr.Annotations[gateway.AnnotationExtAuthUser] = owner
		policy := desiredApplicationExtAuthSecurityPolicy(srr, autheliaNSForSRR(srr))
		if owner != "alice" && owner != "bob" {
			if _, routeErr := desiredL4AuthzRoute(GatewayRef{}, srr, autheliaNSForSRR(srr)); policy != nil || routeErr == nil || autheliaNSForSRR(srr) != "" {
				t.Fatalf("accepted invalid tenant %q", owner)
			}
			continue
		}
		got, _, _ := unstructured.NestedString(policy.Object, "spec", "extAuth", "http", "pathOverride")
		if got != "/api/verify/tenants/"+owner {
			t.Fatalf("check for tenant %q has context %q", owner, got)
		}
	}
}

func TestApplicationEntryMigrationWaitsForGatewayBeforeTrustingOriginalHeaders(t *testing.T) {
	ctx := t.Context()
	gw := GatewayRef{}
	srr := desktopEntrance()
	srr.SetName("app-olares-app-files")
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	route.SetNamespace(srr.Namespace)
	route.SetName(srr.Name)
	route.SetGeneration(1)
	setOwnerSRR(route, srr)
	want := parentRefsForSRR(gw, srr)
	public := copyAnyStringMap(want[0].(map[string]any))
	public["sectionName"] = defaultGatewaySectN
	if err := unstructured.SetNestedSlice(route.Object, []any{public, want[0]}, "spec", "parentRefs"); err != nil {
		t.Fatal(err)
	}
	legacy := desiredApplicationExtAuthSecurityPolicy(srr, autheliaNSForSRR(srr))
	unstructured.RemoveNestedField(legacy.Object, "spec", "extAuth", "http", "pathOverride")
	if err := unstructured.SetNestedField(legacy.Object, AutheliaVerifyPath, "spec", "extAuth", "http", "path"); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(route, legacy).Build()
	assertReady := func(want bool) {
		t.Helper()
		got, err := entryAuthMigrationReady(ctx, c, gw, srr)
		if err != nil || got != want {
			t.Fatalf("migration ready = %v, %v, want %v", got, err, want)
		}
	}
	assertReady(false)
	if err := c.Get(ctx, types.NamespacedName{Namespace: route.GetNamespace(), Name: route.GetName()}, route); err != nil {
		t.Fatal(err)
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if len(parents) != 1 || !slices.ContainsFunc(parents, func(ref any) bool {
		return ref.(map[string]any)["sectionName"] == l4MTLSGatewaySectN
	}) {
		t.Fatalf("old route still exposes a non-Entry listener: %v", parents)
	}
	observe := func(generation int64) {
		t.Helper()
		status := []any{map[string]any{
			"controllerName": "gateway.envoyproxy.io/gatewayclass-controller", "parentRef": want[0],
			"conditions": []any{
				map[string]any{"type": "Accepted", "status": "True", "observedGeneration": generation},
				map[string]any{"type": "ResolvedRefs", "status": "True", "observedGeneration": generation},
			},
		}}
		if err := unstructured.SetNestedSlice(route.Object, status, "status", "parents"); err != nil {
			t.Fatal(err)
		}
		if err := c.Update(ctx, route); err != nil {
			t.Fatal(err)
		}
	}
	route.SetGeneration(2)
	observe(1)
	assertReady(false)
	live := legacy.DeepCopy()
	if err := c.Get(ctx, types.NamespacedName{Namespace: live.GetNamespace(), Name: live.GetName()}, live); err != nil {
		t.Fatal(err)
	}
	if path, _, _ := unstructured.NestedString(live.Object, "spec", "extAuth", "http", "path"); path != AutheliaVerifyPath {
		t.Fatal("the transition replaced the authorization policy before Entry was accepted")
	}
	observe(2)
	assertReady(true)
}

func TestReconcileSharedRouteAuthModeNoneSkipsExtAuthAndStampsUser(t *testing.T) {
	ctx := context.Background()
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sys-auth",
			Namespace: "user-space-alice",
			Annotations: map[string]string{
				gateway.AnnotationExtAuthUser:  "alice",
				gateway.AnnotationAuthMode:     gateway.AuthModeNone,
				gateway.AnnotationStampBFLUser: "alice",
			},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns:  []string{"auth.alice.olares.com"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "authelia-svc", Port: 80},
		},
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "authelia-svc", Namespace: "user-space-alice"},
		Spec: corev1.ServiceSpec{
			Ports: []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP}},
		},
	}
	c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	res, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != ReasonReconciled {
		t.Fatalf("reason = %q", res.Reason)
	}

	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(securityPolicyGVK)
	err = c.Get(ctx, types.NamespacedName{Namespace: "user-space-alice", Name: "sys-auth-extauth"}, policy)
	if err == nil {
		t.Fatal("auth-mode=none must not create ExtAuth SecurityPolicy")
	}

	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(ctx, types.NamespacedName{Namespace: "user-space-alice", Name: "sys-auth"}, route); err != nil {
		t.Fatalf("HTTPRoute: %v", err)
	}
	mustIncludeParentSection(t, route, l4MTLSGatewaySectN)
	rules, found, err := unstructured.NestedSlice(route.Object, "spec", "rules")
	if err != nil || !found || len(rules) == 0 {
		t.Fatalf("rules missing: %v", err)
	}
	rule, _ := rules[0].(map[string]any)
	filters, _ := rule["filters"].([]any)
	foundStamp := false
	for _, f := range filters {
		fm, _ := f.(map[string]any)
		mod, _ := fm["requestHeaderModifier"].(map[string]any)
		set, _ := mod["set"].([]any)
		for _, item := range set {
			h, _ := item.(map[string]any)
			if h["name"] == "X-BFL-USER" && h["value"] == "alice" {
				foundStamp = true
			}
		}
	}
	if !foundStamp {
		t.Fatalf("filters=%#v want X-BFL-USER stamp", filters)
	}
}

func TestReconcileSharedRouteGatewayModeCreatesApplicationExtAuth(t *testing.T) {
	ctx := context.Background()
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-blog-web",
			Namespace: "blog-alice",
			Annotations: map[string]string{
				"gateway.olares.io/extauth-user": "alice",
			},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:     srrv1alpha1.RouteModeGateway,
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns:  []string{"blog.example.net"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "web", Port: 80},
		},
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "blog-alice"},
		Spec: corev1.ServiceSpec{
			Ports: []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP}},
		},
	}
	c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	res, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != ReasonReconciled {
		t.Fatalf("reason = %q", res.Reason)
	}

	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(securityPolicyGVK)
	if err := c.Get(ctx, types.NamespacedName{Namespace: "blog-alice", Name: "app-blog-web-extauth"}, got); err != nil {
		t.Fatalf("get ExtAuth SecurityPolicy: %v", err)
	}
	if _, found, _ := unstructured.NestedMap(got.Object, "spec", "jwt"); found {
		t.Fatal("application SecurityPolicy must not contain jwt")
	}
	path, found, err := unstructured.NestedString(got.Object, "spec", "extAuth", "http", "pathOverride")
	if err != nil || !found || path != "/api/verify/tenants/alice" {
		t.Fatalf("extAuth path = %q found=%v err=%v", path, found, err)
	}

	grant := &unstructured.Unstructured{}
	grant.SetGroupVersionKind(referenceGrantGVK)
	if err := c.Get(ctx, types.NamespacedName{
		Namespace: autheliaNSForSRR(srr),
		Name:      autheliaReferenceGrantName(srr),
	}, grant); err != nil {
		t.Fatalf("get Authelia ReferenceGrant: %v", err)
	}

	jwks := &unstructured.Unstructured{}
	jwks.SetGroupVersionKind(referenceGrantGVK)
	if err := c.Get(ctx, types.NamespacedName{
		Namespace: CallerJWTJWKSServiceNamespace,
		Name:      jwksReferenceGrantName(srr),
	}, jwks); err == nil {
		t.Fatal("application SRR must not create JWKS ReferenceGrant")
	}
	patch := entryPatchObject(GatewayRef{}, types.NamespacedName{Namespace: srr.Namespace, Name: srr.Name})
	key := types.NamespacedName{Namespace: patch.GetNamespace(), Name: patch.GetName()}
	if err := c.Get(ctx, key, patch); err != nil {
		t.Fatal(err)
	}
	srr.Spec.RouteMode = srrv1alpha1.RouteModeDirect
	if res, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr); err != nil || res.Reason != ReasonDirectMode {
		t.Fatalf("direct transition: %+v, %v", res, err)
	}
	if err := c.Get(ctx, key, patch); !apierrors.IsNotFound(err) {
		t.Fatalf("obsolete patch after direct transition: %v", err)
	}
}

func TestReconcileSharedRouteGatewayModeCreatesSecurityPolicy(t *testing.T) {
	ctx := context.Background()
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-shared", Namespace: "demo-shared"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:    srrv1alpha1.RouteModeGateway,
			HostPatterns: []string{"*.shared.olares.com"},
			Upstream:     srrv1alpha1.UpstreamRef{ServiceName: "api", Port: 80},
		},
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "demo-shared"},
		Spec: corev1.ServiceSpec{
			Ports: []corev1.ServicePort{{Port: 80, Protocol: corev1.ProtocolTCP}},
		},
	}
	c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(meshedServiceObjects(svc, srr)...).Build()

	res, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != ReasonReconciled {
		t.Fatalf("reason = %q, want %q", res.Reason, ReasonReconciled)
	}

	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(securityPolicyGVK)
	if err := c.Get(ctx, types.NamespacedName{Namespace: "demo-shared", Name: "demo-shared-jwt-authn"}, got); err != nil {
		t.Fatalf("get SecurityPolicy: %v", err)
	}

	grant := &unstructured.Unstructured{}
	grant.SetGroupVersionKind(referenceGrantGVK)
	if err := c.Get(ctx, types.NamespacedName{
		Namespace: CallerJWTJWKSServiceNamespace,
		Name:      jwksReferenceGrantName(srr),
	}, grant); err != nil {
		t.Fatalf("get JWKS ReferenceGrant: %v", err)
	}
	from, found, err := unstructured.NestedSlice(grant.Object, "spec", "from")
	if err != nil || !found || len(from) != 1 {
		t.Fatalf("spec.from = %#v err=%v", from, err)
	}
	from0, ok := from[0].(map[string]any)
	if !ok || from0["kind"] != "SecurityPolicy" || from0["namespace"] != "demo-shared" {
		t.Fatalf("spec.from[0] = %#v", from0)
	}
	to, found, err := unstructured.NestedSlice(grant.Object, "spec", "to")
	if err != nil || !found || len(to) != 1 {
		t.Fatalf("spec.to = %#v err=%v", to, err)
	}
	to0, ok := to[0].(map[string]any)
	if !ok || to0["kind"] != "Service" || to0["name"] != CallerJWTJWKSServiceName {
		t.Fatalf("spec.to[0] = %#v", to0)
	}
}

func TestJWKSReferenceGrantSurvivesReconciliationOfSiblingRoutes(t *testing.T) {
	ctx := context.Background()
	application := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name: "app-router-console", Namespace: "router-shared",
			Annotations: map[string]string{gateway.AnnotationExtAuthUser: "alice"},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			RouteMode:     srrv1alpha1.RouteModeGateway,
		},
	}
	shared := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-router-api", Namespace: application.Namespace},
		Spec:       srrv1alpha1.SharedRouteRegistrySpec{RouteMode: srrv1alpha1.RouteModeGateway},
	}
	sibling := shared.DeepCopy()
	sibling.Name = "shared-router-other"
	sibling.Spec.RouteMode = srrv1alpha1.RouteModeDirect
	otherTenant := shared.DeepCopy()
	otherTenant.Namespace = "unrelated-shared"
	c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(application, shared, sibling, otherTenant).Build()
	grantKey := types.NamespacedName{Namespace: CallerJWTJWKSServiceNamespace, Name: jwksReferenceGrantName(shared)}
	getGrant := func() error {
		grant := &unstructured.Unstructured{}
		grant.SetGroupVersionKind(referenceGrantGVK)
		return c.Get(ctx, grantKey, grant)
	}
	if err := applyJWKSReferenceGrant(ctx, c, shared); err != nil {
		t.Fatal(err)
	}
	if err := applyJWKSReferenceGrant(ctx, c, application); err != nil {
		t.Fatal(err)
	}
	if err := getGrant(); err != nil {
		t.Fatalf("application reconciliation withdrew the Shared grant: %v", err)
	}
	if err := deleteJWKSReferenceGrant(ctx, c, sibling); err != nil {
		t.Fatal(err)
	}
	if err := getGrant(); err != nil {
		t.Fatalf("direct-mode sibling withdrew the Shared grant: %v", err)
	}
	shared.Spec.RouteMode = srrv1alpha1.RouteModeDirect
	if err := c.Update(ctx, shared); err != nil {
		t.Fatal(err)
	}
	if err := deleteJWKSReferenceGrant(ctx, c, shared); err != nil {
		t.Fatal(err)
	}
	if err := getGrant(); !apierrors.IsNotFound(err) {
		t.Fatalf("last Shared route cleanup should withdraw its namespace grant, got %v", err)
	}
}

func TestReconcileSharedRouteDirectModeDeletesSecurityPolicy(t *testing.T) {
	ctx := context.Background()
	srr := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-shared", Namespace: "demo-shared"},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			RouteMode:    srrv1alpha1.RouteModeDirect,
			HostPatterns: []string{"*.shared.olares.com"},
			Upstream:     srrv1alpha1.UpstreamRef{ServiceName: "api"},
		},
	}
	policy := desiredSharedRouteSecurityPolicy(srr)
	grant := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": referenceGrantAPIVersion,
		"kind":       "ReferenceGrant",
		"metadata": map[string]any{
			"name":      jwksReferenceGrantName(srr),
			"namespace": CallerJWTJWKSServiceNamespace,
		},
	}}
	grant.SetGroupVersionKind(referenceGrantGVK)
	c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(srr, policy, grant).Build()

	res, err := reconcileRouteFixture(ctx, c, GatewayRef{}, srr)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason != ReasonDirectMode {
		t.Fatalf("reason = %q, want %q", res.Reason, ReasonDirectMode)
	}

	got := &unstructured.Unstructured{}
	got.SetGroupVersionKind(securityPolicyGVK)
	if err := c.Get(ctx, types.NamespacedName{Namespace: "demo-shared", Name: "demo-shared-jwt-authn"}, got); err == nil {
		t.Fatal("expected SecurityPolicy to be deleted")
	}
	gotGrant := &unstructured.Unstructured{}
	gotGrant.SetGroupVersionKind(referenceGrantGVK)
	if err := c.Get(ctx, types.NamespacedName{
		Namespace: CallerJWTJWKSServiceNamespace,
		Name:      jwksReferenceGrantName(srr),
	}, gotGrant); err == nil {
		t.Fatal("expected JWKS ReferenceGrant to be deleted")
	}
}

func TestPolicyClassChangeRetainsForeignOrTerminatingPolicy(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		t.Run(map[bool]string{false: "finalizing", true: "foreign"}[foreign], func(t *testing.T) {
			srr := desktopEntrance()
			srr.UID = "current"
			old := desiredSharedRouteSecurityPolicy(srr)
			old.SetName(srr.Name + SecurityPolicySuffix)
			setOwnerSRR(old, srr)
			if foreign {
				refs := old.GetOwnerReferences()
				refs[0].UID = "other"
				old.SetOwnerReferences(refs)
			} else {
				old.SetFinalizers([]string{"fixture.olares.io/hold"})
			}
			c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(old).Build()
			if err := applySecurityPolicy(t.Context(), c, srr); err == nil {
				t.Fatal("class change advanced while the old policy was active")
			}
			obj := old.DeepCopy()
			if err := c.Get(t.Context(), types.NamespacedName{Namespace: srr.Namespace, Name: old.GetName()}, obj); err != nil {
				t.Fatal(err)
			}
			if foreign && obj.GetDeletionTimestamp() != nil {
				t.Fatal("foreign policy was marked for deletion")
			}
			err := c.Get(t.Context(), types.NamespacedName{Namespace: srr.Namespace, Name: srr.Name + ApplicationExtAuthSuffix}, obj)
			if foreign && !apierrors.IsNotFound(err) || !foreign && err != nil {
				t.Fatalf("unexpected replacement policy: %v", err)
			}
		})
	}
}

func TestFailedReplacementPreservesActiveAuthorization(t *testing.T) {
	srr := desktopEntrance()
	srr.UID = "current"
	old := desiredSharedRouteSecurityPolicy(srr)
	old.SetName(srr.Name + SecurityPolicySuffix)
	setOwnerSRR(old, srr)
	writeFailure := errors.New("cannot create replacement")
	c := fake.NewClientBuilder().WithScheme(testSchemeWithSecurityPolicy(t)).WithObjects(old).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			return writeFailure
		},
	}).Build()
	if err := applySecurityPolicy(t.Context(), c, srr); !errors.Is(err, writeFailure) {
		t.Fatalf("unexpected reconcile result: %v", err)
	}
	obj := old.DeepCopy()
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(old), obj); err != nil || obj.GetDeletionTimestamp() != nil {
		t.Fatalf("active authorization was withdrawn: %v", err)
	}
}
