package server

import (
	"encoding/json"
	discoverygrpc "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	statusv1 "google.golang.org/genproto/googleapis/rpc/status"
	"net/http"
	"strings"
	"testing"
)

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

func TestWithdrawnRouteRequiresRemovalACK(t *testing.T) {
	h := newHealthTracker()
	h.expect(&cachev3.Snapshot{})
	h.openDeltaStream(1)
	const route = "https_443_old_routes"
	kind := resourcev3.RouteType
	h.received(1, &discoverygrpc.DeltaDiscoveryRequest{TypeUrl: kind, InitialResourceVersions: map[string]string{route: "live"}})
	if _, _, err := h.acceptedEntryListeners(); err == nil {
		t.Fatal("unacknowledged withdrawal counted as ready")
	}
	for _, nonce := range []string{"reject", "accept"} {
		h.sent(1, &discoverygrpc.DeltaDiscoveryResponse{TypeUrl: kind, Nonce: nonce, RemovedResources: []string{route}})
		req := &discoverygrpc.DeltaDiscoveryRequest{TypeUrl: kind, ResponseNonce: nonce}
		if nonce == "reject" {
			req.ErrorDetail = &statusv1.Status{Code: 3}
		}
		h.received(1, req)
		if _, _, err := h.acceptedEntryListeners(); (err == nil) != (nonce == "accept") {
			t.Fatalf("withdrawal %s: %v", nonce, err)
		}
	}
}
