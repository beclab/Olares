package apiserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/emicklei/go-restful/v3"
)

const headscaleSelfMeshPath = "/headscale/policy/self-mesh"

var headscaleDevicePath = regexp.MustCompile(`^/headscale/node/[0-9]+$`)

func (h *Handler) registerDesktopHeadscale(ws *restful.WebService) {
	ws.Route(ws.GET("/headscale/node").To(h.desktopHeadscale))
	ws.Route(ws.PATCH("/headscale/node/{id}").To(h.desktopHeadscale))
	ws.Route(ws.DELETE("/headscale/node/{id}").To(h.desktopHeadscale))
	ws.Route(ws.GET(headscaleSelfMeshPath).To(h.desktopHeadscale))
	ws.Route(ws.PUT(headscaleSelfMeshPath).To(h.desktopHeadscale))
}

func (h *Handler) desktopHeadscale(req *restful.Request, resp *restful.Response) {
	if owner, _ := req.Request.Context().Value(desktopIdentity{}).(string); owner == "" || owner != getCurrentUser(req) {
		http.Error(resp, "Forbidden", http.StatusForbidden)
		return
	}
	tenant := getCurrentUser(req)
	serveDesktopHeadscale(resp, req.Request, tenant, "headscale-desktop.os-network:8002", desktopBackendHTTPClient, func(ctx context.Context) (bool, error) {
		owner, err := kubesphere.GetOwner(ctx, h.kubeConfig)
		return owner == tenant, err
	})
}

func serveDesktopHeadscale(w http.ResponseWriter, r *http.Request, tenant, backend string, client *http.Client, isOwner func(context.Context) (bool, error)) {
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/app-service/v1")
	valid := (r.Method == http.MethodGet && (path == "/headscale/node" || path == headscaleSelfMeshPath)) ||
		(r.Method == http.MethodPut && path == headscaleSelfMeshPath) ||
		((r.Method == http.MethodPatch || r.Method == http.MethodDelete) && headscaleDevicePath.MatchString(path))
	if !valid || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	tokens := r.Header.Values("X-Authorization")
	if len(tokens) != 1 || !headscaleTokenMatchesTenant(tokens[0], tenant) {
		http.Error(w, "VPN token does not match the desktop tenant", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPut {
		owner, err := isOwner(r.Context())
		if err != nil {
			http.Error(w, "Unable to verify VPN policy permissions", http.StatusServiceUnavailable)
			return
		}
		if !owner {
			http.Error(w, "VPN policy changes require the system owner", http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			http.Error(w, "Unable to read VPN policy request", http.StatusRequestEntityTooLarge)
			return
		}
		var policy map[string]json.RawMessage
		var enabled *bool
		if json.Unmarshal(body, &policy) != nil || len(policy) != 1 || json.Unmarshal(policy["enabled"], &enabled) != nil || enabled == nil {
			http.Error(w, "VPN policy requires a boolean enabled field", http.StatusBadRequest)
			return
		}
		r = r.Clone(r.Context())
		r.Body = io.NopCloser(bytes.NewBufferString(`{"enabled":` + strconv.FormatBool(*enabled) + `}`))
	}
	forwardDesktopBackend(w, r, backend, path, strings.TrimPrefix(tokens[0], "Bearer "), client)
}

// The wrapper verifies the signature and expiry. Reject a mismatch before a
// different tenant's token can be used on this desktop's authenticated route.
func headscaleTokenMatchesTenant(authorization, tenant string) bool {
	token := strings.TrimPrefix(authorization, "Bearer ")
	if tenant == "" || len(token) > 16384 || strings.ContainsAny(token, " ,\t\r\n") {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Username string `json:"username"`
	}
	return json.Unmarshal(payload, &claims) == nil && claims.Username == tenant
}
