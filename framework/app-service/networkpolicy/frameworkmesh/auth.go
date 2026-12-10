// Package frameworkmesh defines the HTTP authorization contracts managed in os-framework.
package frameworkmesh

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

const Namespace = "os-framework"
const AuthServer = "auth-backend-http"
const EntryVerify = "authelia-entry-verify"
const EntryVerifyPort = 9092

// Resolve the readiness contract from the same immutable release as the native grant.
var activationCatalog = rules.Derived(func() *systemrules.Catalog {
	c, err := systemrules.Decode(rules.Activation())
	if err != nil {
		panic(err)
	}
	return c
})

func activationRoute(name string) systemrules.Route {
	for _, r := range activationCatalog().Routes {
		if r.Name == name {
			return r
		}
	}
	panic("missing activation route: " + name)
}

var activationLogin = rules.Derived(func() systemrules.Route { return activationRoute("activation-login") })
var activationVault = rules.Derived(func() systemrules.Route { return activationRoute("activation-vault") })
var activationPreflight = rules.Derived(func() systemrules.Route { return activationRoute("activation-vault-preflight") })

func EntryVerifyMatches() []any { return activationLogin().Matches() }

// The controller binds each active tenant’s role identities to these shared routes.
// Each password reset has its own tenant-specific path and authorization.
func tenantAuthListeners() []unstructured.Unstructured {
	objects := []unstructured.Unstructured{listener(AuthServer)}
	for _, api := range rules.TenantAuth("") {
		r := routeObjects(AuthServer, api.Name, []any{httpMatch(api.Method, api.Path, "Exact", "")}, nil)
		objects = append(objects, r[0])
	}
	return append(objects, protectedCalls(AuthServer)...)
}

// GatewayVerifyMethods returns the supported business methods for Envoy's /api/verify check.
func GatewayVerifyMethods() []string {
	return slices.Clone(activationLogin().Methods)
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
		grants = append(grants, AuthGrant{Method: "GET", Path: "/api/verify", Tenants: a.ActivationTenants})
		for _, rule := range rules.TenantAuth("") {
			grants = append(grants, AuthGrant{Method: rule.Method, Path: rule.Path, Tenants: a.ActivationTenants})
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
			identities = append(identities, principal("legacy-proxy", tenant))
		}
		if grant.Vault {
			identities = append(identities, principal("vault", ""))
		}
		objects = append(objects, routeObjects(AuthServer, name, []any{httpMatch(grant.Method, grant.Path, "Exact", "")}, identities)...)
	}
	// Publish the deny listener last so a previously unenrolled target cannot
	// be made strict before its route, identity and authorization objects exist.
	return append(objects, listener(AuthServer)), nil
}

func VerificationServer() unstructured.Unstructured {
	return listener(EntryVerify)
}
