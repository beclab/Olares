package apiserver

import (
	"context"
	"net/http"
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
		machine := verifiedRead(r, peers, projection.DesktopReadPath)
		if machine || desktop && verifiedOperation(r, peers) {
			if owner := projection.DesktopOwner(ctx, h.identityReader, pin, peers[0]); owner != "" && callerAllowed(r, owner, machine) {
				local := r.Clone(context.WithValue(r.Context(), desktopIdentity{}, owner))
				if machine {
					local.Header.Del(constants.BflUserKey)
				}
				next.ServeHTTP(w, local)
				return
			}
		}
		http.Error(w, "Forbidden", http.StatusForbidden)
	})
}

// callerIsOwner accepts a request without a user, or one naming exactly the
// owner of the authenticated workload.
func callerIsOwner(r *http.Request, owner string) bool {
	users := r.Header.Values(constants.BflUserKey)
	return len(users) == 0 || len(users) == 1 && users[0] == owner
}

// callerAllowed lets a machine read omit the user. A user request must name
// exactly the owner of the authenticated workload.
func callerAllowed(r *http.Request, owner string, machine bool) bool {
	users := r.Header.Values(constants.BflUserKey)
	if machine {
		return len(users) == 0 || len(users) == 1 && users[0] == owner
	}
	return len(users) == 1 && users[0] == owner
}

func verifiedRead(r *http.Request, peers []string, path string) bool {
	ok := len(peers) == 1 && peers[0] != "" && r.URL.RawPath == "" && r.URL.RawQuery == "" && !r.URL.ForceQuery &&
		r.Method == http.MethodGet && r.RequestURI == path && r.URL.Path == path &&
		r.ContentLength == 0 && len(r.TransferEncoding) == 0
	for _, name := range []string{"Remote-User", "Authorization", "X-Authorization", "Cookie", "X-Caller-User", "X-Caller-Appid", "X-Olares-Caller-Jwt", "X-HTTP-Method-Override", "X-Method-Override", "X-Original-URL", "X-Rewrite-URL"} {
		ok = ok && len(r.Header.Values(name)) == 0
	}
	return ok
}

// Authenticate the tenant route before dispatching to the existing
// handlers. Only the registered identity can supply the owner.
func bflRequests(next http.Handler, owner func(context.Context, string) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers := r.Header.Values("L5d-Client-Id")
		bfl := false
		for _, id := range peers {
			bfl = bfl || strings.Contains(id, "bytetrade-controller.")
		}
		if !bfl && !strings.HasPrefix(r.URL.Path, projection.BFLPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		read := r.Method == http.MethodGet && r.ContentLength == 0 && len(r.TransferEncoding) == 0
		if bfl && strings.HasPrefix(r.URL.Path, projection.BFLPrefix) && (read || r.Method == http.MethodPost && r.URL.Path != projection.BFLListPath) &&
			r.URL.RawQuery == "" && len(r.Header.Values("X-Authorization")) == 0 && verifiedOperation(r, peers) {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			if user := owner(ctx, peers[0]); user != "" && callerAllowed(r, user, read) {
				local := r.Clone(context.WithValue(r.Context(), desktopIdentity{}, user))
				resource := strings.TrimPrefix(r.URL.Path, projection.BFLPrefix)
				const api = "/app-service/v1/"
				switch {
				case resource == "apps":
					local.URL.Path = api + "user-apps/" + user
				case resource == "metrics":
					local.URL.Path = api + "users/" + user + "/metrics"
				case strings.HasPrefix(resource, "subjects/"):
					local.URL.Path = api + "apps/" + strings.TrimPrefix(resource, "subjects/") + "/subject"
				case strings.HasPrefix(resource, "providers/"):
					local.URL.Path = api + "apps/provider-registry/" + strings.TrimPrefix(resource, "providers/")
				case strings.HasPrefix(resource, "applications/"), resource == "perms", strings.HasPrefix(resource, "perms/"):
					local.URL.Path = api + resource
				default:
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				}
				local.RequestURI = local.URL.Path
				if read {
					local.Header.Del(constants.BflUserKey)
				}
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
	u := r.URL
	if len(peers) != 1 || peers[0] == "" ||
		!strings.HasPrefix(u.Path, "/app-service/v1/") || (u.Path == projection.DesktopReadPath && (r.Method != http.MethodPut || u.RawQuery != "")) ||
		u.RawPath != "" || u.EscapedPath() != u.Path || path.Clean(u.Path) != u.Path || strings.ContainsAny(u.Path, "%;\\") ||
		u.ForceQuery || len(u.RawQuery) > 8192 || r.RequestURI != u.RequestURI() {
		return false
	}
	for _, header := range []string{"Remote-User", "Authorization", "Cookie", "X-Caller-User", "X-Caller-Appid", "X-Olares-Caller-Jwt", "X-HTTP-Method-Override", "X-Method-Override", "X-Original-URL", "X-Rewrite-URL"} {
		if len(r.Header.Values(header)) != 0 {
			return false
		}
	}
	if strings.HasPrefix(u.Path, "/app-service/v1/headscale/") {
		return len(r.Header.Values("X-Authorization")) == 1 && u.RawQuery == ""
	}
	return len(r.Header.Values("X-Authorization")) == 0
}
