package apiserver

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/emicklei/go-restful/v3"
)

const hamiDashboardPrefix = "/app-service/v1/hami"

// The handler owns its API surface. A traffic policy may restrict reachability
// of these operations, never register a new arbitrary backend path.
var dashboardOperations = [...]struct{ Method, Path string }{
	{http.MethodPost, hamiDashboardPrefix + "/api/vgpu/v1/gpus"},
	{http.MethodGet, hamiDashboardPrefix + "/api/vgpu/v1/gpu"},
	{http.MethodPost, hamiDashboardPrefix + "/api/vgpu/v1/containers"},
	{http.MethodGet, hamiDashboardPrefix + "/api/vgpu/v1/container"},
	{http.MethodPost, hamiDashboardPrefix + "/api/vgpu/v1/nodes"},
	{http.MethodPost, hamiDashboardPrefix + "/api/vgpu/v1/monitor/query/instant-vector"},
	{http.MethodPost, hamiDashboardPrefix + "/api/vgpu/v1/monitor/query/range-vector"},
}

var desktopBackendHTTPClient = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConnsPerHost:   8,
		ResponseHeaderTimeout: 40 * time.Second,
	},
	Timeout:       45 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (h *Handler) registerDashboardHAMI(ws *restful.WebService) {
	for _, operation := range dashboardOperations {
		path := strings.TrimPrefix(operation.Path, "/app-service/v1")
		ws.Route(ws.Method(operation.Method).Path(path).To(h.dashboardHAMI))
	}
}

func (h *Handler) dashboardHAMI(req *restful.Request, resp *restful.Response) {
	if owner, _ := req.Request.Context().Value(desktopIdentity{}).(string); owner == "" || owner != getCurrentUser(req) {
		http.Error(resp, "Forbidden", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(req.Request.Context(), 20*time.Second)
	defer cancel()
	serveDashboardHAMI(resp, req.Request.WithContext(ctx), "hami-webui.kube-system:3000", desktopBackendHTTPClient, func(ctx context.Context) (bool, error) {
		return kubesphere.IsAdmin(ctx, h.kubeConfig, getCurrentUser(req))
	})
}

func serveDashboardHAMI(w http.ResponseWriter, r *http.Request, backend string, client *http.Client, isAdmin func(context.Context) (bool, error)) {
	allowed := false
	for _, operation := range dashboardOperations {
		if r.Method == operation.Method && r.URL.EscapedPath() == operation.Path {
			allowed = true
			break
		}
	}
	if !allowed {
		http.NotFound(w, r)
		return
	}
	admin, err := isAdmin(r.Context())
	if err != nil {
		http.Error(w, "Unable to verify dashboard permissions", http.StatusServiceUnavailable)
		return
	}
	if !admin {
		http.Error(w, "GPU dashboard requires an administrator", http.StatusForbidden)
		return
	}
	if len(r.URL.RawQuery) > 8192 {
		http.Error(w, "GPU dashboard query is too large", http.StatusRequestURITooLong)
		return
	}
	forwardDesktopBackend(w, r, backend, strings.TrimPrefix(r.URL.Path, hamiDashboardPrefix), "", client)
}

func forwardDesktopBackend(w http.ResponseWriter, r *http.Request, backend, path, token string, client *http.Client) {
	var body io.Reader
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			http.Error(w, "Unable to read desktop request", http.StatusRequestEntityTooLarge)
			return
		}
		body = bytes.NewReader(data)
	}
	target := url.URL{Scheme: "http", Host: backend, Path: path, RawQuery: r.URL.RawQuery}
	upstream, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), body)
	if err != nil {
		http.Error(w, "Unable to prepare desktop request", http.StatusBadGateway)
		return
	}
	if body != nil {
		upstream.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		upstream.Header.Set("X-Authorization", token)
	}
	result, err := client.Do(upstream)
	if err != nil {
		http.Error(w, "Desktop backend is unavailable", http.StatusBadGateway)
		return
	}
	defer result.Body.Close()
	if result.StatusCode >= 300 && result.StatusCode < 400 {
		http.Error(w, "Unexpected desktop backend redirect", http.StatusBadGateway)
		return
	}
	if contentType := result.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(result.StatusCode)
	_, _ = io.Copy(w, result.Body)
}
