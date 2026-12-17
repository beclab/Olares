package external_network

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-resty/resty/v2"
)

type accountTransport func(*http.Request) (*http.Response, error)

func (f accountTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestNativeAccount(t *testing.T) {
	t.Setenv("TRAFFIC_INTEGRATION_NATIVE", "true")
	p := filepath.Join(t.TempDir(), "token")
	var calls int
	var bearer string
	code := 200
	client := resty.New().SetRedirectPolicy(resty.NoRedirectPolicy()).SetTransport(accountTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		b, err := io.ReadAll(r.Body)
		if err != nil || string(b) != `{"name":"alice@example.test"}` || r.Method != "POST" || r.URL.String() != "http://integration-api.os-protected:8090/native/tenant/alice/space-account" ||
			r.Header.Get("Authorization") != "Bearer "+bearer || r.Header.Get("l5d-require-id") != "integration.os-protected.serviceaccount.identity.os-mesh.cluster.local" || r.Header.Get("X-Bfl-User") != "" {
			t.Fatal("account request escaped its tenant or audience")
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}, "Location": {"http://other.invalid"}}, Body: io.NopCloser(strings.NewReader(`{"code":0,"message":"private","data":{"raw_data":{"access_token":"private","userid":"alice"}}}`))}, nil
	}))
	get := func(user string) (*IntegrationAccount, error) {
		return getAccount(t.Context(), user, "alice@example.test", p, client)
	}
	if _, err := get("alice"); err == nil {
		t.Fatal("missing credential accepted")
	}
	for _, next := range []string{"fixture-a", "fixture-b"} {
		bearer = next
		if err := os.WriteFile(p, []byte(next), 0600); err != nil {
			t.Fatal(err)
		}
		acc, err := get("alice")
		if err != nil || acc.UserID != "alice" {
			t.Fatal("rotated credential rejected")
		}
	}
	for _, s := range []int{307, 403, 503} {
		code = s
		if _, err := get("alice"); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unsafe failure")
		}
	}
	if _, err := get("alice/../bob"); err == nil {
		t.Fatal("unbound tenant")
	}
	t.Setenv("TRAFFIC_INTEGRATION_NATIVE", "")
	if _, err := get("alice"); err == nil || calls != 5 {
		t.Fatal("unexpected fallback")
	}
}
