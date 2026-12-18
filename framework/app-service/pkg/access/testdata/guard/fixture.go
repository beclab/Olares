//go:build accessenvtest

// Package guard bridges the Service reference in a production registration
// to the loopback TLS listener of a standalone envtest API server.
package guard

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	reg "k8s.io/api/admissionregistration/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func Install(t *testing.T, a access.Authority, uid types.UID, digest string, server *httptest.Server) (*reg.ValidatingWebhookConfiguration, func(*rest.Config)) {
	t.Helper()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	hooks, err := a.Registration(ca, uid, digest)
	if err != nil {
		t.Fatal(err)
	}
	service := hooks.Webhooks[0].ClientConfig.Service
	url := server.URL + *service.Path
	for i := range hooks.Webhooks {
		config := &hooks.Webhooks[i].ClientConfig
		config.Service = nil
		config.URL = ptr.To(url)
	}
	// Only translate the test listener. Keep live CA, selectors, rules, pins
	// and RBAC. Any other URL must still fail validation.
	return hooks, func(cfg *rest.Config) {
		cfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
			return roundTrip(func(req *http.Request) (*http.Response, error) {
				if req.Method != "GET" || req.URL.Path != "/apis/admissionregistration.k8s.io/v1/validatingwebhookconfigurations/"+access.GuardName {
					return next.RoundTrip(req)
				}
				req = req.Clone(req.Context())
				req.Header.Set("Accept", "application/json")
				resp, err := next.RoundTrip(req)
				if err != nil || resp.StatusCode != http.StatusOK {
					return resp, err
				}
				defer resp.Body.Close()
				var live reg.ValidatingWebhookConfiguration
				if err = json.NewDecoder(resp.Body).Decode(&live); err != nil {
					return nil, err
				}
				for i := range live.Webhooks {
					c := &live.Webhooks[i].ClientConfig
					if c.Service == nil && ptr.Deref(c.URL, "") == url {
						c.Service = service
						c.URL = nil
					}
				}
				data, err := json.Marshal(live)
				if err != nil {
					return nil, err
				}
				resp.Body = io.NopCloser(bytes.NewReader(data))
				resp.ContentLength = int64(len(data))
				resp.Header.Del("Content-Length")
				return resp, nil
			})
		})
	}
}
