package v2alpha1

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	providerSelectorHeader = "X-Provider-Proxy"
	providerSelectorPrefix = "ref:v1/"
	activationProvider     = "authelia-backend-provider"
)

var canonicalProviderPath = regexp.MustCompile(`^/[A-Za-z0-9_~-]+(/[A-Za-z0-9_~-]+)*$`)

type canonicalProviderKey struct{}

// BindProviderHTTPMesh makes the identity of a provider invariant across mesh
// authorization and application RBAC. It must only wrap the Provider listener.
func BindProviderHTTPMesh(tenant string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ref, err := providerHTTPMeshRef(r, tenant)
		if err != nil {
			http.Error(w, "Provider request is outside the registered route", http.StatusForbidden)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), canonicalProviderKey{}, ref)))
	}
}

func providerHTTPMeshRef(r *http.Request, tenant string) (string, error) {
	// Match the raw, origin-form path used for the Linkerd rule. Preserve the
	// query for application RBAC. Do not authorize a decoded or rewritten path.
	path, _, _ := strings.Cut(r.RequestURI, "?")
	if !canonicalProviderPath.MatchString(path) || r.URL.Path != path || r.URL.Host != "" {
		return "", fmt.Errorf("noncanonical Provider path")
	}

	selectors := r.Header.Values(providerSelectorHeader)
	if path == "/api/reset" || strings.HasPrefix(path, "/api/reset/") {
		namespace := "user-system-" + tenant
		host := activationProvider + "." + namespace
		if r.Method != http.MethodPost || path != "/api/reset/"+tenant+"/password" ||
			(r.Host != host && r.Host != host+":28080") || r.URL.ForceQuery || r.URL.RawQuery != "" ||
			len(selectors) != 0 || len(r.Header.Values("X-Forwarded-Host")) != 0 {
			return "", fmt.Errorf("invalid activation password route")
		}
		return namespace + "/" + activationProvider, nil
	}

	if len(selectors) != 1 {
		return "", fmt.Errorf("expected one Provider selector")
	}
	ref, valid := strings.CutPrefix(selectors[0], providerSelectorPrefix)
	namespace, provider, separated := strings.Cut(ref, "/")
	if !valid || !separated || len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Label(provider)) != 0 {
		return "", fmt.Errorf("invalid Provider reference")
	}
	return ref, nil
}

func canonicalProviderFrom(ctx context.Context) (string, bool) {
	ref, ok := ctx.Value(canonicalProviderKey{}).(string)
	return ref, ok
}
