package apiserver

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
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
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	u := r.URL
	if err != nil || !addr.Addr().Unmap().IsLoopback() || pin == "" || u.RawPath != "" || u.EscapedPath() != u.Path || path.Clean(u.Path) != u.Path || strings.ContainsAny(u.Path, "%;\\") || r.RequestURI != u.RequestURI() || u.ForceQuery || len(u.RawQuery) > 8192 {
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
	if len(owners) != 1 || len(validation.IsDNS1123Label(owners[0])) != 0 || h.identityReader == nil {
		return false
	}
	owner := owners[0]
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var control, ns core.Namespace
	var user iam.User
	key := client.ObjectKey{Name: "user-space-" + owner}
	if h.identityReader.Get(ctx, client.ObjectKey{Name: access.Namespace}, &control) != nil {
		return false
	}
	fences, _, err := access.Scope(&control, pin)
	if err != nil || fences[key.Name].UID == "" || h.identityReader.Get(ctx, key, &ns) != nil || ns.UID != fences[key.Name].UID || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive ||
		ns.Labels[security.NamespaceTypeLabel] != security.UserSpace || ns.Labels[security.NamespaceOwnerLabel] != owner ||
		h.identityReader.Get(ctx, client.ObjectKey{Name: owner}, &user) != nil || user.UID == "" || user.DeletionTimestamp != nil {
		return false
	}
	// The tenant UID label is absent on namespaces installed by 1.12.9.
	id := ns.Labels[security.TenantUID]
	return id == string(user.UID) || id == "" && !ns.CreationTimestamp.IsZero() && !user.CreationTimestamp.IsZero() && !user.CreationTimestamp.After(ns.CreationTimestamp.Time)
}
