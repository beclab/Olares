package apiserver

import (
	"context"
	"net/http"
	"net/netip"
	"path"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"k8s.io/apimachinery/pkg/types"
)

type desktopIdentity struct{}

// Called before routing so an unrecognized desktop request cannot reach a
// legacy endpoint or one of its authentication exceptions.
func (h *Handler) desktopReads(next http.Handler, pin types.UID) http.Handler {
	h.desktopOnly = true
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers := r.Header.Values("L5d-Client-Id")
		desktop := false
		for _, peer := range peers {
			desktop = desktop || strings.Contains(peer, "system-frontend.")
		}
		if !desktop && !(r.Method == http.MethodGet && r.URL.Path == projection.DesktopReadPath) {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		var owner string
		if verifiedRead(r, peers, projection.DesktopReadPath) {
			owner = projection.DesktopOwner(ctx, h.identityReader, pin, peers[0], time.Now())
		} else if desktop && verifiedOperation(r, peers) {
			owner = projection.DesktopOperationOwner(ctx, h.identityReader, pin, peers[0], r.Method, r.URL.Path, time.Now())
		}
		if owner != "" {
			local := r.Clone(context.WithValue(r.Context(), desktopIdentity{}, owner))
			local.Header.Set(constants.BflUserKey, owner)
			next.ServeHTTP(w, local)
			return
		}
		http.Error(w, "Forbidden", http.StatusForbidden)
	})
}

func verifiedRead(r *http.Request, peers []string, path string) bool {
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	ok := err == nil && addr.Addr().Unmap().IsLoopback() && len(peers) == 1 && peers[0] != "" && r.URL.RawPath == "" && r.URL.RawQuery == "" && !r.URL.ForceQuery &&
		r.Method == http.MethodGet && r.RequestURI == path && r.URL.Path == path &&
		r.ContentLength == 0 && len(r.TransferEncoding) == 0
	for _, name := range []string{constants.BflUserKey, "Remote-User", "Authorization", "X-Authorization", "Cookie", "X-Caller-User", "X-Caller-Appid", "X-Olares-Caller-Jwt"} {
		ok = ok && len(r.Header.Values(name)) == 0
	}
	return ok
}

// Only the registered identity supplies the owner. Reuse the existing list
// handler, including its shared application visibility checks.
func bflAppList(next http.Handler, owner func(context.Context, string) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers := r.Header.Values("L5d-Client-Id")
		bfl := false
		for _, id := range peers {
			bfl = bfl || strings.Contains(id, "bytetrade-controller.")
		}
		if !bfl && r.URL.Path != projection.BFLListPath {
			next.ServeHTTP(w, r)
			return
		}
		if bfl && verifiedRead(r, peers, projection.BFLListPath) {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			if user := owner(ctx, peers[0]); user != "" {
				local := r.Clone(r.Context())
				local.URL.Path = "/app-service/v1/user-apps/" + user
				local.RequestURI = local.URL.Path
				local.Header.Set(constants.BflUserKey, user)
				next.ServeHTTP(w, local)
				return
			}
		}
		http.Error(w, "Forbidden", http.StatusForbidden)
	})
}

// Require the exact path delivered by Linkerd and reject caller-controlled
// identity or method overrides. The VPN wrapper authenticates its own token.
func verifiedOperation(r *http.Request, peers []string) bool {
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	u := r.URL
	if err != nil || !addr.Addr().Unmap().IsLoopback() || len(peers) != 1 || peers[0] == "" ||
		!strings.HasPrefix(u.Path, "/app-service/v1/") || u.Path == projection.DesktopReadPath ||
		u.RawPath != "" || u.EscapedPath() != u.Path || path.Clean(u.Path) != u.Path || strings.ContainsAny(u.Path, "%;\\") ||
		u.ForceQuery || len(u.RawQuery) > 8192 || r.RequestURI != u.RequestURI() {
		return false
	}
	for _, header := range []string{constants.BflUserKey, "Remote-User", "Authorization", "Cookie", "X-Caller-User", "X-Caller-Appid", "X-Olares-Caller-Jwt", "X-HTTP-Method-Override", "X-Method-Override"} {
		if len(r.Header.Values(header)) != 0 {
			return false
		}
	}
	if strings.HasPrefix(u.Path, "/app-service/v1/headscale/") {
		return len(r.Header.Values("X-Authorization")) == 1 && u.RawQuery == ""
	}
	return len(r.Header.Values("X-Authorization")) == 0
}
