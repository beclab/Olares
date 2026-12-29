package utils

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type verifyTransport func(*http.Request) (*http.Response, error)

func (f verifyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestAutheliaTokenVerify(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"verified", 200, `{"username":"alice","sid":"example","groups":["owner"]}`, "alice"},
		{"missing username", 200, `{"sid":"example"}`, ""},
		{"empty username", 200, `{"username":" "}`, ""},
		{"invalid", 200, `{"username":"alice","status":"invalid token"}`, ""},
		{"malformed", 200, `{"username":"alice"}{}`, ""},
		{"expired", 400, `"Expired JWT"`, ""},
		{"limited", 429, "private response", ""},
		{"unavailable", 503, "private response", ""},
		{"redirect", 307, "", ""},
		{"network", 0, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := *tokenVerifyClient
			client.Transport = verifyTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls != 1 || r.Method != "POST" || r.URL.String() != "http://authelia-backend.os-framework.svc.cluster.local:9091/auth/token/verify" {
					t.Fatalf("unexpected verification request")
				}
				if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Service-Account-Token") != "" {
					t.Fatal("unexpected request headers")
				}
				data, err := io.ReadAll(r.Body)
				r.Body.Close()
				if err != nil || string(data) != `{"access_token":"test-token"}` {
					t.Fatal("incorrect verification payload")
				}
				if tc.status == 0 {
					return nil, fmt.Errorf("private response")
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"http://other.invalid/"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			name, err := verifyAccessToken(&client, "test-token")
			if calls != 1 || name != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("unexpected result: calls=%d, username=%q, err=%v", calls, name, err)
			}
			if err != nil && (strings.Contains(err.Error(), "private response") || strings.Contains(err.Error(), "test-token")) {
				t.Fatal("sensitive verification details exposed")
			}
		})
	}
}
