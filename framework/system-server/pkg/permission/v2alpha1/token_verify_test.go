package v2alpha1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"bytetrade.io/web3os/system-server/pkg/constants"
	"k8s.io/apiserver/pkg/authentication/request/union"
)

const validVerification = `{"username":"alice","groups":["owner"],"exp":4102444800,"sid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mfa":0}`

func TestVerifyContractAndRevocation(t *testing.T) {
	oldOwner := constants.Owner
	constants.Owner = "alice"
	t.Cleanup(func() { constants.Owner = oldOwner })
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if r.Method != "POST" || r.URL.RequestURI() != "/auth/token/verify" || r.Header.Get("Content-Type") != "application/json" ||
			r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Service-Account-Token") != "" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["access_token"] != "sample" {
			t.Error("unexpected verification request")
		}
		if calls.Add(1) > 1 {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, validVerification)
	}))
	defer srv.Close()
	auth := newTokenAuthenticator(t.Context(), srv.URL)
	req := httptest.NewRequest("GET", "/", nil)
	if _, ok, err := auth.AuthenticateRequest(req); ok || err != nil {
		t.Fatal("must pass through without token")
	}
	req.Header.Set(constants.AuthorizationTokenKey, "other")
	req.AddCookie(&http.Cookie{Name: constants.AuthTokenCookieName, Value: "sample"})
	got, ok, err := auth.AuthenticateRequest(req)
	if err != nil || !ok || got.User.GetName() != "alice" || got.User.GetUID() != "alice" || len(got.User.GetGroups()) != 1 || got.User.GetGroups()[0] != "owner" {
		t.Fatal("wrong user or groups", err)
	}
	req.Header.Del("Cookie")
	req.Header.Set(constants.AuthorizationTokenKey, "sample")
	req.Header.Set(constants.AutheliaNonceKey, constants.Nonce)
	chain := union.NewFailOnError(auth, &autheliaNonceAuthenticator{})
	_, ok, err = chain.AuthenticateRequest(req)
	if ok || err == nil || calls.Load() != 2 {
		t.Fatal("revoked token reused or bypassed")
	}
	req.Header.Del(constants.AuthorizationTokenKey)
	if _, ok, err := chain.AuthenticateRequest(req); err != nil || !ok {
		t.Fatal("nonce-only request failed", err)
	}
}

func TestVerifyErrors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
		want   int
	}{
		{"busy", 429, "", 429}, {"unavailable", 503, "", 503}, {"invalid", 400, "", 401},
		{"missing identity", 200, `{}`, 503}, {"expired", 200, `{"username":"alice","sid":"abc","exp":1}`, 401},
		{"malformed", 200, "<html>", 503}, {"redirect", 302, "", 503},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			}))
			defer srv.Close()
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set(constants.AuthorizationTokenKey, "sample")
			w := httptest.NewRecorder()
			WithAuthentication(newTokenAuthenticator(t.Context(), srv.URL), nil, func(http.ResponseWriter, *http.Request) { t.Error("unauthenticated request reached handler") })(w, req)
			if w.Code != tt.want || (tt.want == 429 && w.Header().Get("Retry-After") != "1") {
				t.Errorf("status %d", w.Code)
			}
		})
	}
}

func TestVerifySharedRetry(t *testing.T) {
	var calls atomic.Int32
	first := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(first)
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, validVerification)
	}))
	defer srv.Close()
	auth := newTokenAuthenticator(t.Context(), srv.URL)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := time.Now()
	result := make(chan error, 12)
	go func() { _, err := auth.verify(ctx, "sample"); result <- err }()
	select {
	case <-first:
	case <-time.After(2 * time.Second):
		t.Fatal("no first attempt")
	}
	cancel()
	if err := <-result; err != context.Canceled {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		go func() { _, err := auth.verify(t.Context(), "sample"); result <- err }()
	}
	for i := 0; i < 12; i++ {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 2 || time.Since(started) < time.Second {
		t.Errorf("expected a single shared retry after 1s, got %d calls", calls.Load())
	}
}

func TestVerifyPersistentRateLimit(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(constants.AuthorizationTokenKey, "sample")
	w := httptest.NewRecorder()
	WithAuthentication(newTokenAuthenticator(t.Context(), srv.URL), nil, func(http.ResponseWriter, *http.Request) {
		t.Error("rate-limited request reached the business handler")
	})(w, req)
	if calls.Load() != 2 || w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("got %d attempts, status %d, Retry-After %q", calls.Load(), w.Code, w.Header().Get("Retry-After"))
	}
}

func TestVerifyLocalLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("verification exceeded the local budget")
	}))
	defer srv.Close()
	auth := newTokenAuthenticator(t.Context(), srv.URL)
	if auth.limit.Limit() != 5 || auth.limit.Burst() != 5 || !auth.limit.AllowN(time.Now(), 5) {
		t.Fatal("unexpected local request budget")
	}
	// The next slot is 200 ms away, beyond the remaining verification deadline.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := auth.verifyToken(ctx, "sample"); err != errVerifyBusy {
		t.Fatalf("expected local rate limit, got %v", err)
	}
}
