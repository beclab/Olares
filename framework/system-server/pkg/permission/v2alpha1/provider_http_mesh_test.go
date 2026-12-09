package v2alpha1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	provider "bytetrade.io/web3os/system-server/pkg/providerregistry/v2alpha1"
	"github.com/brancz/kube-rbac-proxy/pkg/authz"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/client-go/informers"
)

type testProviderAuthorizer func(authorizer.Attributes) authorizer.Decision

func (f testProviderAuthorizer) Authorize(_ context.Context, a authorizer.Attributes) (string, authorizer.Decision, string, error) {
	return "fixture-backend", f(a), "", nil
}

func TestDesktopListSecretUsesTenantProviderRBAC(t *testing.T) {
	const target = "secret.user-system-alice:28080"
	const path = "/ListSecret?workspace=settings"
	factory := informers.NewSharedInformerFactory(nil, 0)
	roles := factory.Rbac().V1()
	role := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "desktop-read", Annotations: map[string]string{
		provider.ProviderRefAnnotation: "user-system-alice/secret", provider.ProviderServiceAnnotation: target,
	}}, Rules: []rbacv1.PolicyRule{{Verbs: []string{"create"}, NonResourceURLs: []string{path}}}}
	if err := roles.ClusterRoles().Informer().GetStore().Add(role); err != nil {
		t.Fatal(err)
	}
	binding := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "desktop-read"},
		RoleRef:  rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role.Name},
		Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: "user-space-alice", Name: "system-frontend"}}}
	if err := roles.ClusterRoleBindings().Informer().GetStore().Add(binding); err != nil {
		t.Fatal(err)
	}
	handler := WithAuthorization(newNonResourceWithServiceRBACAuthorizor(factory, nil), &authz.Config{},
		func(w http.ResponseWriter, r *http.Request) {
			if service, _ := ProviderServiceFrom(r.Context()); service != target {
				t.Fatalf("unexpected authorized backend %q", service)
			}
			w.WriteHeader(http.StatusNoContent)
		})
	for _, tc := range []struct {
		tenant, method, uri string
		status              int
	}{
		{"alice", "POST", path, http.StatusNoContent},
		{"bob", "POST", path, http.StatusForbidden},
		{"alice", "GET", path, http.StatusForbidden},
		{"alice", "POST", "/ListSecret?workspace=other", http.StatusForbidden},
	} {
		r := httptest.NewRequest(tc.method, tc.uri, nil)
		r.Host = target
		principal := &user.DefaultInfo{Name: "system:serviceaccount:user-space-" + tc.tenant + ":system-frontend"}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r.WithContext(request.WithUser(r.Context(), principal)))
		if w.Code != tc.status {
			t.Errorf("%s %s %s: status %d, want %d", tc.tenant, tc.method, tc.uri, w.Code, tc.status)
		}
	}
}

func TestProviderHTTPMeshSelectsTheCanonicalProviderForRBAC(t *testing.T) {
	const ref = "user-system-alice/example"
	r := httptest.NewRequest(http.MethodGet, "/api/status?view=summary", nil)
	r.Header.Set("X-Provider-Proxy", "ref:v1/"+ref)
	r.Header.Set("X-Forwarded-Host", "secondary.test")
	r = r.WithContext(request.WithUser(r.Context(), &user.DefaultInfo{Name: "alice"}))
	handler := WithAuthorization(testProviderAuthorizer(func(a authorizer.Attributes) authorizer.Decision {
		if a.GetResource() != ref || a.GetPath() != "/api/status?view=summary" {
			t.Fatalf("RBAC saw another Provider or request path: %q %q", a.GetResource(), a.GetPath())
		}
		return authorizer.DecisionAllow
	}), &authz.Config{}, func(w http.ResponseWriter, r *http.Request) {
		if service, _ := ProviderServiceFrom(r.Context()); service != "fixture-backend" {
			t.Fatalf("application RBAC did not resolve the backend: %q", service)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	recorder := httptest.NewRecorder()
	BindProviderHTTPMesh("alice", handler).ServeHTTP(recorder, r)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("canonical request failed: %d", recorder.Code)
	}

	// The versioned selector and the compatibility address format remain
	// distinct during a rolling update.
	if _, err := url.Parse(provider.GetXForwardedHost(r)); err == nil {
		t.Fatal("strict selector was accepted as a compatibility authority")
	}
}

func TestProviderHTTPMeshRetainsBFLResetAndRejectsOtherRequests(t *testing.T) {
	const bflAuthority = "authelia-backend-provider.user-system-alice:28080"
	const reset = "/api/reset/alice/password"
	for _, tc := range []struct {
		name, method, path, host string
		selectors                []string
		forwarded                string
		ref                      string
	}{
		{name: "unchanged BFL request", method: "POST", path: reset, host: bflAuthority, ref: "user-system-alice/authelia-backend-provider"},
		{name: "another tenant", method: "POST", path: "/api/reset/bob/password", host: bflAuthority},
		{name: "ordinary Provider cannot select activation reset", method: "POST", path: reset, host: bflAuthority, selectors: []string{"ref:v1/user-system-alice/example"}},
		{name: "wrong BFL host", method: "POST", path: reset, host: "unrelated.test"},
		{name: "wrong BFL method", method: "GET", path: reset, host: bflAuthority},
		{name: "unapproved forwarded authority", method: "POST", path: reset, host: bflAuthority, forwarded: "unrelated.test"},
		{name: "reset query", method: "POST", path: reset + "?view=other", host: bflAuthority},
		{name: "BFL guard path", method: "POST", path: "/api/reset", host: bflAuthority},
		{name: "legacy authority", method: "GET", path: "/api/status", host: "example.user-system-alice"},
		{name: "missing version", method: "GET", path: "/api/status", selectors: []string{"user-system-alice/example"}},
		{name: "duplicate selector", method: "GET", path: "/api/status", selectors: []string{"ref:v1/user-system-alice/example", "ref:v1/user-system-alice/other"}},
		{name: "malformed selector", method: "GET", path: "/api/status", selectors: []string{"ref:v1/user-system-alice"}},
		{name: "noncanonical path", method: "GET", path: "/api/status/", selectors: []string{"ref:v1/user-system-alice/example"}},
		{name: "denied root", method: "GET", path: "/", selectors: []string{"ref:v1/user-system-alice/example"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Host = tc.host
			for _, selector := range tc.selectors {
				r.Header.Add("X-Provider-Proxy", selector)
			}
			if tc.forwarded != "" {
				r.Header.Set("X-Forwarded-Host", tc.forwarded)
			}
			recorder := httptest.NewRecorder()
			handler := BindProviderHTTPMesh("alice", func(w http.ResponseWriter, r *http.Request) {
				ref, _ := canonicalProviderFrom(r.Context())
				if tc.ref == "" || ref != tc.ref {
					t.Fatalf("unexpected canonical Provider: %q", ref)
				}
				w.WriteHeader(http.StatusNoContent)
			})
			handler.ServeHTTP(recorder, r)
			want := http.StatusForbidden
			if tc.ref != "" {
				want = http.StatusNoContent
			}
			if recorder.Code != want {
				t.Fatalf("status=%d, want %d", recorder.Code, want)
			}
		})
	}
}

type fixtureRoleGetter struct{ role *rbacv1.ClusterRole }

func (g fixtureRoleGetter) GetClusterRole(context.Context, string) (*rbacv1.ClusterRole, error) {
	return g.role, nil
}

func TestStrictProviderDoesNotFallBackToRawServiceOrAliasRole(t *testing.T) {
	route := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	route.Header.Set("X-Provider-Proxy", "ref:v1/user-system-alice/example")
	role := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "fixture", Annotations: map[string]string{
		provider.ProviderRefAnnotation:     "user-system-alice/example",
		provider.ProviderServiceAnnotation: "example.user-system-alice:8080",
	}}}
	resolver := &nonResourceWithServiceRuleResolver{clusterRoleGetter: fixtureRoleGetter{role}}
	ref := rbacv1.RoleRef{Kind: "ClusterRole", Name: role.Name}
	BindProviderHTTPMesh("alice", func(_ http.ResponseWriter, r *http.Request) {
		canonical := role.Annotations[provider.ProviderRefAnnotation]
		if _, _, err := resolver.GetRoleReferenceRules(r.Context(), ref, canonical); err != nil {
			t.Fatalf("canonical role rejected: %v", err)
		}
		delete(role.Annotations, provider.ProviderRefAnnotation)
		if _, _, err := resolver.GetRoleReferenceRules(r.Context(), ref, role.Annotations[provider.ProviderServiceAnnotation]); err == nil {
			t.Fatal("strict Provider accepted an unbound raw service role")
		}
	}).ServeHTTP(httptest.NewRecorder(), route)
	if _, _, err := resolver.GetRoleReferenceRules(context.Background(), ref, role.Annotations[provider.ProviderServiceAnnotation]); err != nil {
		t.Fatalf("compatibility service binding changed: %v", err)
	}
}
