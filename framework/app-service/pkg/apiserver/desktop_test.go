package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/stretchr/testify/require"
)

func TestDesktopReadsNeverFallsBack(t *testing.T) {
	peer := "system-frontend.example.serviceaccount.identity.os-mesh.cluster.local"
	const path = projection.DesktopReadPath
	h := &Handler{}
	server := h.desktopReads(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), "pin")
	for _, tc := range []struct {
		method, path, peer, header string
		status                     int
	}{
		{"GET", path, "", "X-Bfl-User", 403},
		{"GET", path, peer, "", 403},
		{"GET", path, peer, "X-Bfl-User", 403},
		{"GET", path, peer, "L5d-Client-Id", 403},
		{"GET", path + "?x=1", peer, "", 403},
		{"GET", path + "/private", peer, "", 403},
		{"GET", "/app-service/v1/apidocs.json", peer, "", 403},
		{"PUT", path, peer, "", 403},
		{"PUT", path, "", "", 204},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.RemoteAddr = "127.0.0.1:4143"
		if tc.peer != "" {
			req.Header.Set("L5d-Client-Id", tc.peer)
		}
		if tc.header != "" {
			req.Header.Add(tc.header, "fake")
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code)
	}
}

func TestBFLReadBindsOneOwner(t *testing.T) {
	const peer = "bytetrade-controller.user-space-alice.serviceaccount.identity.os-mesh.cluster.local"
	const path = projection.BFLListPath
	calls := 0
	server := bflAppList(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.RequestURI != "/app-service/v1/user-apps/alice" || r.URL.Path != r.RequestURI || r.Header.Get("X-Bfl-User") != "alice" {
			t.Fatal("owner not applied")
		}
		w.WriteHeader(http.StatusNoContent)
	}), func(_ context.Context, id string) string {
		if id == peer {
			return "alice"
		}
		return ""
	})
	for _, tc := range []struct {
		path, header, addr, method string
		want                       int
	}{
		{path, "", "127.0.0.1:4143", "GET", 204},
		{path + "?user=bob", "", "127.0.0.1:4143", "GET", 403},
		{"/app-service/v1/user-apps/bob", "", "127.0.0.1:4143", "GET", 403},
		{path, "X-Bfl-User", "127.0.0.1:4143", "GET", 403},
		{path, "Cookie", "127.0.0.1:4143", "GET", 403},
		{path, "L5d-Client-Id", "127.0.0.1:4143", "GET", 403},
		{path, "", "10.0.0.1:4143", "GET", 403},
		{path, "", "127.0.0.1:4143", "POST", 403},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.RemoteAddr = tc.addr
		r.Header.Set("L5d-Client-Id", peer)
		if tc.header != "" {
			r.Header.Add(tc.header, "fake")
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != tc.want || r.URL.Path == "/app-service/v1/user-apps/alice" {
			t.Fatal("unexpected response or mutated caller")
		}
	}
	if calls != 1 {
		t.Fatal("unexpected list calls")
	}
}
