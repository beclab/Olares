// Package frameworkmesh defines the HTTP authorization contracts managed in os-framework.
package frameworkmesh

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

const Namespace = "os-framework"
const AuthServer = "auth-backend-http"
const EntryVerify = "authelia-entry-verify"
const EntryVerifyPort = 9092

// EntryVerifyMatches describes the methods supported by the native Auth listener.
func EntryVerifyMatches() []any {
	var matches []any
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		matches = append(matches, httpMatch(method, "/api/verify", "Exact", ""))
	}
	return matches
}

// The controller binds each active tenant’s role identities to these shared routes.
// Each password reset has its own tenant-specific path and authorization.
func tenantAuthListeners() []unstructured.Unstructured {
	objects := []unstructured.Unstructured{server(AuthServer, 9091, map[string]any{"app": "authelia-backend"})}
	for _, api := range []struct{ name, method, path string }{
		{"state", "GET", "/api/state"},
		{"firstfactor", "POST", "/api/firstfactor"},
		{"totp", "POST", "/api/secondfactor/totp"},
		{"refresh", "POST", "/api/refresh"},
		{"logout", "POST", "/api/logout"},
	} {
		r := routeObjects(AuthServer, "auth-frontend-"+api.name, []any{httpMatch(api.method, api.path, "Exact", "")}, nil)
		objects = append(objects, r[0])
	}
	objects = append(objects, routeObjects(AuthServer, "auth-cli-password",
		[]any{httpMatch("POST", "^/cli/api/reset/[a-z0-9]([-a-z0-9]*[a-z0-9])?/password$", "RegularExpression", "")},
		[]any{serviceAccount(Namespace, "provider-sa")})...)
	return append(objects, routeObjects(AuthServer, "auth-vault-verify", []any{httpMatch("GET", "/api/verify", "Exact", "")},
		[]any{serviceAccount(Namespace, "bfl-vault")})...)
}

// GatewayVerifyMethods returns the supported business methods for Envoy's /api/verify check.
func GatewayVerifyMethods() []string {
	return []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
}

type AuthGrant struct {
	Method  string   `json:"method"`
	Path    string   `json:"path"`
	Tenants []string `json:"tenants,omitempty"`
	Vault   bool     `json:"vault,omitempty"`
}

// LegacyAuth is only imported from an existing strict release. A fresh cluster
// has no such enrollment. In particular, discovering a new User never extends it.
type LegacyAuth struct {
	Enforce           bool        `json:"enforce"`
	ActivationTenants []string    `json:"activationTenants,omitempty"`
	Grants            []AuthGrant `json:"grants,omitempty"`
}

var authPath = regexp.MustCompile("^/api(/[A-Za-z0-9_-]+)+$")
var activation = []struct{ method, path string }{
	{"GET", "/api/verify"}, {"GET", "/api/state"}, {"POST", "/api/firstfactor"},
	{"POST", "/api/secondfactor/totp"}, {"POST", "/api/refresh"}, {"POST", "/api/logout"},
}

func validTenant(name string) bool {
	return len(name) <= 51 && len(validation.IsDNS1123Label(name)) == 0
}

func (a LegacyAuth) Objects() ([]unstructured.Unstructured, error) {
	if !a.Enforce {
		if len(a.Grants)+len(a.ActivationTenants) != 0 {
			return nil, fmt.Errorf("Auth grants without a strict listener")
		}
		return nil, nil
	}
	grants := slices.Clone(a.Grants)
	if len(a.ActivationTenants) != 0 {
		for _, rule := range activation {
			grants = append(grants, AuthGrant{Method: rule.method, Path: rule.path, Tenants: a.ActivationTenants})
		}
		for _, tenant := range a.ActivationTenants {
			grants = append(grants, AuthGrant{Method: "POST", Path: "/api/reset/" + tenant + "/password", Tenants: []string{tenant}})
		}
	}
	var objects []unstructured.Unstructured
	seen := map[string]bool{}
	for _, grant := range grants {
		token := grant.Method + " " + grant.Path
		if !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, grant.Method) ||
			!authPath.MatchString(grant.Path) || seen[token] || len(grant.Tenants) == 0 && !grant.Vault {
			return nil, fmt.Errorf("invalid or duplicate Auth grant %q", token)
		}
		seen[token] = true
		name := fmt.Sprintf("auth-backend-http-%x", sha256.Sum256([]byte(token)))[:len("auth-backend-http-")+24]
		if token == "GET /api/verify" {
			name = "auth-backend-verify"
		}
		var identities []any
		tenants := slices.Clone(grant.Tenants)
		slices.Sort(tenants)
		for i, tenant := range tenants {
			if !validTenant(tenant) || i > 0 && tenants[i-1] == tenant {
				return nil, fmt.Errorf("invalid tenant for Auth grant %q", token)
			}
			identities = append(identities, serviceAccount("user-system-"+tenant, "bytetrade-sys-ops"))
		}
		if grant.Vault {
			identities = append(identities, serviceAccount(Namespace, "bfl-vault"))
		}
		objects = append(objects, routeObjects(AuthServer, name, []any{httpMatch(grant.Method, grant.Path, "Exact", "")}, identities)...)
	}
	// Publish the deny listener last so a previously unenrolled target cannot
	// be made strict before its route, identity and authorization objects exist.
	return append(objects, server(AuthServer, 9091, map[string]any{"app": "authelia-backend"})), nil
}

func VerificationServer() unstructured.Unstructured {
	return server(EntryVerify, EntryVerifyPort, map[string]any{"app": "authelia-backend"})
}
