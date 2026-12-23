package appinstaller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func testDeleter(t *testing.T, url string) (*appCacheDeleter, string) {
	t.Helper()
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte("tok-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &appCacheDeleter{
		URL:       url,
		TokenPath: tokenPath,
		Client:    &http.Client{Timeout: 2 * time.Second},
		Backoff:   []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond},
	}, tokenPath
}

func TestAppCacheDeleteSuccess(t *testing.T) {
	var calls int32
	var got appCacheDeleteRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type = %q", ct)
		}
		if tok := r.Header.Get("X-Noderoute-Token"); tok != "tok-1" {
			t.Errorf("token = %q", tok)
		}
		if r.Header.Get("X-Terminus-Node") != "" {
			t.Errorf("unexpected X-Terminus-Node")
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	d, _ := testDeleter(t, srv.URL)
	if err := d.Delete(context.Background(), "alice", []string{"/appA/", "appB", "appA", "/"}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if got.User != "alice" || strings.Join(got.Dirs, ",") != "appA,appB" {
		t.Fatalf("body = %+v", got)
	}
}

func TestAppCacheDeleteNoDirsSkips(t *testing.T) {
	d, _ := testDeleter(t, "http://127.0.0.1:1")
	if err := d.Delete(context.Background(), "alice", []string{"", "/"}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestAppCacheDeleteRetriesOn500(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"nodes":[{"node":"olares","status":"deleted"},{"node":"worker","status":"unreachable","message":"no pod"}]}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	d, _ := testDeleter(t, srv.URL)
	if err := d.Delete(context.Background(), "alice", []string{"appA"}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestAppCacheDeleteGivesUpWithFailedNodes(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"nodes":[{"node":"olares","status":"deleted"},{"node":"worker","status":"timeout"}]}`))
	}))
	defer srv.Close()

	d, _ := testDeleter(t, srv.URL)
	err := d.Delete(context.Background(), "alice", []string{"appA"})
	de, ok := err.(*appCacheDeleteError)
	if !ok {
		t.Fatalf("err = %v, want *appCacheDeleteError", err)
	}
	if calls != 5 {
		t.Fatalf("calls = %d, want 5", calls)
	}
	if len(de.Nodes) != 1 || de.Nodes[0].Node != "worker" || de.Nodes[0].Status != "timeout" {
		t.Fatalf("nodes = %+v", de.Nodes)
	}
}

func TestAppCacheDeleteNoRetryOn4xx(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusBadRequest} {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			w.WriteHeader(code)
		}))
		d, _ := testDeleter(t, srv.URL)
		err := d.Delete(context.Background(), "alice", []string{"appA"})
		srv.Close()
		if err == nil {
			t.Fatalf("code %d: want error", code)
		}
		if calls != 1 {
			t.Fatalf("code %d: calls = %d, want 1", code, calls)
		}
	}
}

func TestAppCacheDeleteReadsTokenEachCall(t *testing.T) {
	var tokens []string
	var tokenPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokens = append(tokens, r.Header.Get("X-Noderoute-Token"))
		if len(tokens) == 1 {
			// Simulate kubelet rotation between attempts.
			_ = os.WriteFile(tokenPath, []byte("tok-2"), 0o600)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	d, p := testDeleter(t, srv.URL)
	tokenPath = p
	if err := d.Delete(context.Background(), "alice", []string{"appA"}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if strings.Join(tokens, ",") != "tok-1,tok-2" {
		t.Fatalf("tokens = %v", tokens)
	}
}

func TestAppCacheDeleteMissingToken(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
	}))
	defer srv.Close()

	d, p := testDeleter(t, srv.URL)
	_ = os.Remove(p)
	if err := d.Delete(context.Background(), "alice", []string{"appA"}); err == nil {
		t.Fatal("want error")
	}
	if calls != 0 {
		t.Fatalf("calls = %d, want 0", calls)
	}
}

func TestClearCacheRecordsEventOnFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"nodes":[{"node":"worker","status":"unreachable"}]}`))
	}))
	defer srv.Close()

	d, _ := testDeleter(t, srv.URL)
	orig := cacheDeleterFactory
	cacheDeleterFactory = func() *appCacheDeleter { return d }
	defer func() { cacheDeleterFactory = orig }()

	h := &HelmOps{
		ctx: context.Background(),
		app: &appcfg.ApplicationConfig{AppName: "demo", Namespace: "demo-alice", OwnerName: "alice"},
	}
	kc := fake.NewSimpleClientset()
	if err := h.ClearCache(kc, []string{"demo"}); err != nil {
		t.Fatalf("ClearCache must not fail uninstall: %v", err)
	}
	evs, err := kc.CoreV1().Events(metav1.NamespaceDefault).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs.Items) != 1 {
		t.Fatalf("events = %d, want 1", len(evs.Items))
	}
	ev := evs.Items[0]
	if ev.Reason != "AppCacheClearFailed" || ev.InvolvedObject.Name != "demo-alice-demo" ||
		!strings.Contains(ev.Message, "worker=unreachable") {
		t.Fatalf("event = %+v", ev)
	}
}
