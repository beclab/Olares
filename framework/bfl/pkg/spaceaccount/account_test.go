package spaceaccount

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGet(t *testing.T) {
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("sa-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	const list = `{"items":[{"id":"c_1","name":"other@olares.com"},{"id":"c_2","name":"alice@olares.com"}]}`
	for name, c := range map[string]struct {
		listStatus, revealStatus int
		list, reveal             string
		want                     string
	}{
		"ok":           {200, 200, list, `{"config":{"user_id":"did"},"material":{"access_token":"space"}}`, ""},
		"not bound":    {200, 200, `{"items":[]}`, ``, "no Olares Space account"},
		"turned off":   {403, 200, `{"error":{"code":"grant_revoked"}}`, ``, "turned off"},
		"needs reauth": {200, 409, list, `{"error":{"code":"needs_reauth"}}`, "expired"},
		"unavailable":  {503, 200, `{"error":{"code":"unavailable"}}`, ``, "HTTP 503"},
		"incomplete":   {200, 200, list, `{"config":{},"material":{"access_token":"space"}}`, "incomplete"},
	} {
		t.Run(name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("Authorization") != "Bearer sa-token" || !strings.HasPrefix(r.Header.Get("l5d-require-id"), "integration.os-protected.") {
					t.Error("missing identity")
				}
				switch r.Method + " " + r.URL.String() {
				case "GET /api/v2/users/alice/credentials?provider=space":
					w.WriteHeader(c.listStatus)
					_, _ = w.Write([]byte(c.list))
				case "POST /api/v2/users/alice/credentials/c_2/reveal":
					w.WriteHeader(c.revealStatus)
					_, _ = w.Write([]byte(c.reveal))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
			}))
			defer s.Close()
			got, err := get(t.Context(), s.URL, "alice", "alice@olares.com", token, httpClient)
			if c.want == "" {
				if err != nil || got.AccessToken != "space" || got.UserID != "did" {
					t.Fatalf("%+v %v", got, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
}
