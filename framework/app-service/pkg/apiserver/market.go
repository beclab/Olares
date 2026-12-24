package apiserver

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"k8s.io/apimachinery/pkg/types"
)

const marketPeer = "market-sa.os-framework.serviceaccount.identity.os-mesh.cluster.local"

// Linkerd authenticates the Market process and authorizes the method and
// path. Market supplies the user after authentication. Check tenant liveness
// again here before invoking the normal application handlers.
func (h *Handler) marketRequests(next http.Handler, pin types.UID) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers := r.Header.Values("L5d-Client-Id")
		for _, peer := range peers {
			if !strings.Contains(peer, "market-sa.") {
				continue
			}
			if len(peers) != 1 || peer != marketPeer || !h.validMarketRequest(r, pin) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) validMarketRequest(r *http.Request, pin types.UID) bool {
	u := r.URL
	if pin == "" || u.RawPath != "" || u.EscapedPath() != u.Path || path.Clean(u.Path) != u.Path || strings.ContainsAny(u.Path, "%;\\") || r.RequestURI != u.RequestURI() || u.ForceQuery || len(u.RawQuery) > 8192 {
		return false
	}
	for _, key := range []string{"Remote-User", "X-Caller-User", "X-Caller-Appid", "X-Olares-Caller-Jwt", "X-HTTP-Method-Override", "X-Method-Override"} {
		if len(r.Header.Values(key)) != 0 {
			return false
		}
	}
	// The provider registry and app status APIs intersect at this literal.
	if u.Path == "/app-service/v1/apps/provider-registry/status" {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	if strings.HasSuffix(u.Path, "/cancel") && (len(query["type"]) != 1 || query.Get("type") != "operate") {
		return false
	}
	owners := r.Header.Values(constants.BflUserKey)
	if len(owners) == 0 {
		switch r.Method + " " + u.Path {
		case "GET /app-service/v1/users/admins", "GET /app-service/v1/all/apps", "GET /app-service/v1/apps/oamvalues", "GET /app-service/v1/middlewares/status", "GET /app-service/v1/terminus/version", "POST /app-service/v1/apps/image-info":
			return true
		}
		return false
	}
	if len(owners) != 1 {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	return projection.TenantActive(ctx, h.identityReader, pin, owners[0])
}
