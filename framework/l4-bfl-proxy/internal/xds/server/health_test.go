package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	discoverygrpc "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	statusv1 "google.golang.org/genproto/googleapis/rpc/status"
)

func TestReadyCheckRequiresCurrentACKAndActiveHTTPS(t *testing.T) {
	h := newHealthTracker()
	snapshot := &cachev3.Snapshot{VersionMap: map[string]map[string]string{
		resourcev3.ListenerType: {"https_443": "new", "https_pp_444": "pass", "stream_udp_dns_53": "optional"},
		resourcev3.RouteType:    {"https_443_alice_routes": "route", "https_444_alice_routes": "proxy-route"},
		resourcev3.ClusterType:  {"app_gateway_edge_forward": "entry", "authelia_backend_alice": "auth"},
		resourcev3.SecretType:   {"l4-app-gateway-client": "cert", "l4-app-gateway-ca": "ca"},
	}}
	snapshot.Resources[cachetypes.Listener] = cachev3.NewResources("listeners", []cachetypes.Resource{
		&listenerv3.Listener{Name: "https_443", FilterChains: []*listenerv3.FilterChain{{Name: "alice"}, {Name: "bob"}}},
	})
	h.expect(snapshot)
	callbacks := h.callbacks()
	if err := callbacks.OnDeltaStreamOpen(t.Context(), 1, ""); err != nil {
		t.Fatal(err)
	}
	for kind, names := range map[string]map[string]string{
		resourcev3.RouteType:   {"https_443_alice_routes": "route", "https_444_alice_routes": "proxy-route"},
		resourcev3.ClusterType: {"app_gateway_edge_forward": "entry", "authelia_backend_alice": "auth"},
		resourcev3.SecretType:  {"l4-app-gateway-client": "cert", "l4-app-gateway-ca": "ca"},
	} {
		// The local Envoy can reconnect with already applied resources.
		if err := callbacks.OnStreamDeltaRequest(1, &discoverygrpc.DeltaDiscoveryRequest{TypeUrl: kind, InitialResourceVersions: names}); err != nil {
			t.Fatal(err)
		}
	}
	active := "old"
	chains := []map[string]string{{"name": "alice"}}
	useAdminHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/config_dump" || r.URL.Query().Get("resource") != "dynamic_listeners" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"configs": []any{
			map[string]any{"name": "https_443", "active_state": map[string]any{"version_info": active, "listener": map[string]any{
				"@type": "type.googleapis.com/envoy.config.listener.v3.Listener", "name": "https_443", "filter_chains": chains,
			}},
				"warming_state": map[string]string{"version_info": "new"}},
			map[string]any{"name": "https_pp_444", "active_state": map[string]string{"version_info": "pass"}},
		}})
	}))

	s := &XdsServer{health: h}
	check := func(want string) {
		t.Helper()
		err := s.ReadyCheck(nil)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("readiness = %v, want %q", err, want)
		}
	}
	check("has not acknowledged")
	send := func(nonce string) {
		t.Helper()
		callbacks.OnStreamDeltaResponse(1, nil, &discoverygrpc.DeltaDiscoveryResponse{
			TypeUrl: resourcev3.ListenerType, Nonce: nonce,
			Resources: []*discoverygrpc.Resource{{Name: "https_443", Version: "new"}, {Name: "https_pp_444", Version: "pass"}},
		})
	}
	ack := func(nonce string, detail *statusv1.Status) {
		t.Helper()
		if err := callbacks.OnStreamDeltaRequest(1, &discoverygrpc.DeltaDiscoveryRequest{
			TypeUrl: resourcev3.ListenerType, ResponseNonce: nonce, ErrorDetail: detail,
		}); err != nil {
			t.Fatal(err)
		}
	}
	send("one")
	ack("stale", nil)
	check("has not acknowledged")
	ack("one", &statusv1.Status{Message: "test rejection"})
	check("has not acknowledged")
	send("two")
	ack("two", nil)
	check("not active at the current xDS version")
	// Envoy 1.38 can keep the previous version when it adds a filter chain in place.
	chains = append(chains, map[string]string{"name": "bob"})
	check("")
	chains[1]["name"] = "another-tenant"
	check("not active at the current xDS version")
	active = "new"
	check("")
	callbacks.OnDeltaStreamClosed(1, nil)
	check("has not acknowledged")
}

func TestEntryReadinessRejectsMissingTLSMaterial(t *testing.T) {
	h := newHealthTracker()
	s := &XdsServer{health: h}
	if err := s.ReadyCheck(nil); err == nil || !strings.Contains(err.Error(), "snapshot not published") {
		t.Fatalf("unexpected initial result: %v", err)
	}
	h.expect(&cachev3.Snapshot{VersionMap: map[string]map[string]string{
		resourcev3.ListenerType: {"https_443": "http", "https_pp_444": "proxy"},
		resourcev3.ClusterType:  {"app_gateway_edge_forward": "entry"},
	}})
	if err := s.ReadyCheck(nil); err == nil || !strings.Contains(err.Error(), "l4-app-gateway-client") {
		t.Fatalf("snapshot without Entry TLS material passed: %v", err)
	}
}

func TestEntryReadinessBeforeFirstUserHTTPS(t *testing.T) {
	h := newHealthTracker()
	h.expect(&cachev3.Snapshot{VersionMap: map[string]map[string]string{
		resourcev3.ListenerType: {"http_81": "redirect"},
	}})
	s := &XdsServer{health: h}
	if err := s.ReadyCheck(nil); err == nil || !strings.Contains(err.Error(), "has not acknowledged") {
		t.Fatalf("bootstrap without an Envoy ADS stream passed: %v", err)
	}
	if err := h.callbacks().OnDeltaStreamOpen(t.Context(), 1, ""); err != nil {
		t.Fatal(err)
	}
	status := http.StatusServiceUnavailable
	useAdminHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/config_dump" || r.URL.Query().Get("resource") != "dynamic_listeners" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{}`))
	}))
	if err := s.ReadyCheck(nil); err == nil || !strings.Contains(err.Error(), "unexpected admin status 503") {
		t.Fatalf("bootstrap without a healthy Envoy admin endpoint passed: %v", err)
	}
	status = http.StatusOK
	if err := s.ReadyCheck(nil); err != nil {
		t.Fatalf("bootstrap with Envoy connected and no HTTPS obligation: %v", err)
	}
}

func TestEntryReadinessAllowsBootstrapWithEntryMTLSOnly(t *testing.T) {
	h := newHealthTracker()
	h.expect(&cachev3.Snapshot{VersionMap: map[string]map[string]string{
		resourcev3.ListenerType: {"http_81": "redirect"},
		resourcev3.SecretType:   {"l4-app-gateway-client": "cert", "l4-app-gateway-ca": "ca"},
	}})
	s := &XdsServer{health: h}
	callbacks := h.callbacks()
	if err := callbacks.OnDeltaStreamOpen(t.Context(), 1, ""); err != nil {
		t.Fatal(err)
	}
	if err := callbacks.OnStreamDeltaRequest(1, &discoverygrpc.DeltaDiscoveryRequest{
		TypeUrl: resourcev3.SecretType,
		InitialResourceVersions: map[string]string{
			"l4-app-gateway-client": "cert",
			"l4-app-gateway-ca":     "ca",
		},
	}); err != nil {
		t.Fatal(err)
	}
	useAdminHandler(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/config_dump" || r.URL.Query().Get("resource") != "dynamic_listeners" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"configs": []any{}})
	}))
	if err := s.ReadyCheck(nil); err != nil {
		t.Fatalf("first-owner bootstrap with Entry mTLS staged before zone certs: %v", err)
	}

	h.expect(&cachev3.Snapshot{VersionMap: map[string]map[string]string{
		resourcev3.ListenerType: {"https_443": "http"},
		resourcev3.SecretType:   {"l4-app-gateway-client": "cert", "l4-app-gateway-ca": "ca"},
	}})
	if err := s.ReadyCheck(nil); err == nil || !strings.Contains(err.Error(), "https_pp_444") {
		t.Fatalf("partial HTTPS obligation must stay fail-closed: %v", err)
	}
}

type adminRoundTripper func(*http.Request) (*http.Response, error)

func (f adminRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func useAdminHandler(t *testing.T, handler http.Handler) {
	t.Helper()
	oldClient := adminClient
	adminClient = &http.Client{Transport: adminRoundTripper(func(r *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, r)
		return recorder.Result(), nil
	})}
	t.Cleanup(func() { adminClient = oldClient })
}

func TestActiveListenerVersionsRejectsBrokenAdminEndpoint(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			useAdminHandler(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte("broken"))
			}))
			if _, err := activeEntryListeners(t.Context(), envoyAdminAddr); err == nil {
				t.Errorf("invalid admin response %d accepted", status)
			}
		})
	}
}
