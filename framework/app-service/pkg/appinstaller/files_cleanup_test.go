package appinstaller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/stretchr/testify/require"
)

func TestCleanupBoundaries(t *testing.T) {
	h := &HelmOps{ctx: t.Context(), app: &appcfg.ApplicationConfig{OwnerName: "alice", AppName: "example"}}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "DELETE" || r.Header.Get("Authorization") != "" || r.Header.Get("l5d-require-id") != "files-server.os-framework.serviceaccount.identity.os-mesh.cluster.local" ||
			r.Header.Get("X-Bfl-User") != "alice" || r.Header.Get("X-Terminus-Node") != "node" || string(b) != `{"dirents":["/example/"]}` {
			t.Error("unexpected Files cleanup scope")
		}
		switch r.URL.Path {
		case "/deny":
			http.Error(w, "private", 403)
		case "/redirect":
			http.Redirect(w, r, "/other", 307)
		case "/ok":
			w.WriteHeader(200)
		default:
			t.Error("unexpected redirect")
		}
	}))
	defer server.Close()
	for _, dir := range []string{"other", "", "/", "a/../b", "x//y", "%2e%2e", "a\\b"} {
		require.Error(t, h.clearFiles(server.URL, "node", []string{dir}))
	}
	for _, suffix := range []string{"/deny", "/redirect"} {
		err := h.clearFiles(server.URL+suffix, "node", []string{"example"})
		require.Error(t, err)
		require.False(t, strings.Contains(err.Error(), "private"))
	}
	require.NoError(t, h.clearFiles(server.URL+"/ok", "node", []string{"example"}))
	h.app.OwnerName = ""
	require.Error(t, h.clearFiles(server.URL, "node", []string{"example"}))
	require.Equal(t, int32(3), calls.Load())
}
