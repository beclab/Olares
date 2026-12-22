package containerd

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type registryRoundTrip func(*http.Request) (*http.Response, error)

func (f registryRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := f(req)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}
func mockProbeClient(f registryRoundTrip) probeClientFunc {
	return func(*tls.Config) *http.Client { return &http.Client{Transport: f} }
}
func probeResponse(code int, challenge, body string) (*http.Response, error) {
	h := http.Header{}
	if challenge != "" {
		h.Set("WWW-Authenticate", challenge)
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
}
func probeError(r ProbeResult) string {
	if r.ErrorCode == nil {
		return ""
	}
	return *r.ErrorCode
}

func TestRegistryProbeOptions(t *testing.T) {
	for _, s := range []string{"", "{}", "  "} {
		o, err := ParseProbeOptions([]byte(s))
		if err != nil || o.Target != "all" || !o.UseSavedAuth {
			t.Fatal(o, err)
		}
	}
	o, err := ParseProbeOptions([]byte(`{"target":"mirrors","use_saved_auth":false}`))
	if err != nil || o.Target != "mirrors" || o.UseSavedAuth {
		t.Fatal(o, err)
	}
	for _, s := range []string{"null", "[]", `{"url":"https://invalid.example"}`, `{"target":null}`, `{"target":"any"}`, `{"use_saved_auth":1}`, `{"use_saved_auth":null}`, `{"username":"x"}`, `{"skip_verify":true}`} {
		if _, err := ParseProbeOptions([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}

func TestRegistryProbeSnapshotAndBearer(t *testing.T) {
	registryTestDirs(t)
	const source = `server="https://registry-1.docker.io"
[header]
Authorization=["Basic dTpw"]
[host."https://b.example/cache/v2"]
[host."https://a.example/custom"]
override_path=true
`
	if err := replaceRegistryHostsFile("docker.io", []byte(source)); err != nil {
		t.Fatal(err)
	}
	targets, err := probeSnapshot("docker.io", ProbeOptions{Target: "all"})
	if err != nil || len(targets) != 3 {
		t.Fatal(err, len(targets))
	}
	if targets[1].url.String() != "https://b.example/cache/v2/?ns=docker.io" || targets[2].url.String() != "https://a.example/custom/?ns=docker.io" {
		t.Fatal(targets[1].url, targets[2].url)
	}
	const challenge = `Bearer realm="https://auth.docker.io/token",service="registry.docker.io"`
	var requests atomic.Int32
	f := mockProbeClient(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		if req.Header.Get("X-Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Error("forwarded session")
		}
		header := req.Header.Get("Authorization")
		switch req.URL.Host {
		case "registry-1.docker.io":
			if req.URL.Path != "/v2/" {
				t.Error("wrong upstream path")
			}
			if header == "" {
				return probeResponse(401, challenge, "")
			}
			if header != "Bearer short-lived" {
				t.Error("wrong upstream authorization")
			}
			return probeResponse(200, "", "{}")
		case "auth.docker.io":
			if header != "Basic dTpw" || req.URL.Query().Get("service") != "registry.docker.io" {
				t.Error("wrong token request")
			}
			return probeResponse(200, "", `{"token":"short-lived"}`)
		case "b.example":
			if header != "" {
				t.Error("sent credential to mirror")
			}
			return nil, context.DeadlineExceeded
		default:
			if header != "" {
				t.Error("sent credential to mirror")
			}
			return probeResponse(401, challenge, "")
		}
	})
	results := runProbes(context.Background(), targets, true, f)
	if requests.Load() != 5 || results[0].AuthStatus != "verified" || results[0].Stage != "verify" || probeError(results[1]) != "timeout" || results[1].Reachable || !results[2].Reachable || probeError(results[2]) != "auth_required" || results[2].HasAuth {
		t.Fatalf("requests=%d results=%+v", requests.Load(), results)
	}
	raw, _ := json.Marshal(results)
	if strings.Contains(string(raw), "dTpw") || strings.Contains(string(raw), "short-lived") {
		t.Fatal("response leaked auth")
	}
	again, _ := os.ReadFile(registryHostsPath("docker.io"))
	if string(again) != source {
		t.Fatal("test changed configuration")
	}
}

func TestRegistryProbeStatus(t *testing.T) {
	const bearer = `Bearer realm="https://example.org/token"`
	const basic = `Basic realm="test"`
	u, _ := url.Parse("https://example.org/v2/")
	for _, tc := range []struct {
		name              string
		first             int
		challenge         string
		use               bool
		second            int
		body              string
		want, code, stage string
	}{
		{"anonymous", 200, "", true, 0, "{}", "not_verified", "", "probe"},
		{"html", 200, "", true, 0, "<html>login</html>", "not_verified", "invalid_registry_response", "probe"},
		{"anonymous-only", 401, basic, false, 0, "", "not_verified", "auth_required", "probe"},
		{"basic", 401, basic, true, 200, "{}", "verified", "", "verify"},
		{"rejected", 401, basic, true, 401, "", "rejected", "auth_rejected", "verify"},
		{"forbidden", 403, "", true, 0, "", "not_verified", "access_denied", "probe"},
		{"throttle", 429, "", true, 0, "", "not_verified", "rate_limited", "probe"},
		{"unsupported", 401, "", true, 0, "", "not_verified", "auth_unsupported", "probe"},
		{"cross-origin", 401, `Bearer realm="https://other.example/token"`, true, 0, "", "not_verified", "untrusted_target", "probe"},
		{"bad-token", 401, bearer, true, 401, "", "rejected", "auth_rejected", "token"},
		{"token-denied", 401, bearer, true, 200, `{"token":"short"}`, "not_verified", "token_rejected", "verify"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			f := mockProbeClient(func(req *http.Request) (*http.Response, error) {
				n++
				if n == 1 {
					if req.Header.Get("Authorization") != "" {
						t.Fatal("initial request sent credentials")
					}
					return probeResponse(tc.first, tc.challenge, tc.body)
				}
				if tc.second == 0 {
					t.Fatal("unexpected authentication")
				}
				if n == 3 {
					return probeResponse(401, bearer, "")
				}
				return probeResponse(tc.second, "", tc.body)
			})
			r := probeOne(context.Background(), probeTarget{kind: "upstream", url: u, config: &tls.Config{}, authorization: "Basic dTpw"}, tc.use, f)
			if !r.Reachable || r.AuthStatus != tc.want || r.Stage != tc.stage || probeError(r) != tc.code {
				t.Fatalf("got %+v %s", r, probeError(r))
			}
		})
	}
}

func TestProbeStrictChallengeAndTimeout(t *testing.T) {
	u, _ := url.Parse("https://example.org/v2/")
	target := probeTarget{url: u, config: &tls.Config{InsecureSkipVerify: true}, authorization: "Basic dTpw"}
	calls := 0
	r := probeOne(context.Background(), target, true, func(c *tls.Config) *http.Client {
		return mockProbeClient(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Header.Get("Authorization") != "" {
				t.Error("sent untrusted credential")
			}
			if !c.InsecureSkipVerify {
				return nil, errors.New("invalid certificate")
			}
			return probeResponse(401, `Basic realm="test"`, "")
		})(c)
	})
	if calls != 2 || !r.Reachable || probeError(r) != "untrusted_target" || r.AuthStatus != "not_verified" {
		t.Fatal(calls, r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	targets := make([]probeTarget, 12)
	for i := range targets {
		targets[i] = target
	}
	var count atomic.Int32
	out := runProbes(ctx, targets, true, mockProbeClient(func(req *http.Request) (*http.Response, error) {
		if count.Add(1) > 4 {
			t.Error("unbounded concurrency")
		}
		<-req.Context().Done()
		return nil, req.Context().Err()
	}))
	for _, p := range out {
		if probeError(p) != "timeout" {
			t.Fatal(p)
		}
	}
}

func TestProbeDisallowsLocalAndMetadataTargets(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:443", "[::1]:443", "169.254.169.254:80", "100.100.100.200:80"} {
		if _, err := probeDial(context.Background(), "tcp", addr); !errors.Is(err, errUntrusted) {
			t.Errorf("unexpected error for %s: %v", addr, err)
		}
	}
}

// Exercise a real TLS handshake, the challenge, and a second authenticated
// exchange. Only the test transport may dial the loopback registry.
func TestRegistryProbeTLSChallenge(t *testing.T) {
	var received atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/" || r.Method != "GET" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Authorization") != "" {
			t.Error("unexpected probe request")
		}
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(401)
			return
		}
		received.Add(1)
		if u, p, ok := r.BasicAuth(); !ok || u != "u" || p != "p" {
			t.Error("wrong credentials")
		}
		_, _ = io.WriteString(w, "{}")
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL + "/v2/")
	target := probeTarget{kind: "upstream", url: u, config: &tls.Config{InsecureSkipVerify: true}, authorization: "Basic dTpw"}
	factory := func(conf *tls.Config) *http.Client {
		client := probeClient(conf)
		client.Transport.(*http.Transport).DialContext = (&net.Dialer{}).DialContext
		return client
	}
	r := probeOne(context.Background(), target, true, factory)
	if probeError(r) != "untrusted_target" || received.Load() != 0 {
		t.Fatal("untrusted TLS accepted", r)
	}
	target.config.RootCAs = x509.NewCertPool()
	target.config.RootCAs.AddCert(srv.Certificate())
	r = probeOne(context.Background(), target, true, factory)
	if probeError(r) != "" || r.AuthStatus != "verified" || received.Load() != 1 {
		t.Fatal("trusted TLS challenge failed", r)
	}
}
