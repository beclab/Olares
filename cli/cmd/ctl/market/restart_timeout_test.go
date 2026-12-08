package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/beclab/Olares/cli/pkg/credential"
)

// The backend answers POST /apps/restart only after the app has stopped and
// been resumed, which can take longer than the factory's timed client allows.
// sendRestart must not be bound by that client's timeout, only by
// restartRequestTimeout.
func TestSendRestartOutlastsTheTimedClient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/app-store/api/v2/apps/restart" {
			http.NotFound(w, r)
			return
		}
		time.Sleep(200 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"message":"Application restarted successfully","data":{"state":"stopped"}}`))
	}))
	t.Cleanup(server.Close)

	// server.Client() hands back one shared client: build two.
	timed := &http.Client{Transport: server.Client().Transport, Timeout: 50 * time.Millisecond}
	untimed := &http.Client{Transport: server.Client().Transport}
	client := NewMarketClient(timed, untimed, &credential.ResolvedProfile{
		MarketURL: server.URL,
		OlaresID:  "alice@olares.com",
	}, "")

	if _, err := client.doRequest(context.Background(), http.MethodPost, "/apps/restart", map[string]any{}); err == nil {
		t.Fatal("precondition: the timed client should give up before the server answers")
	}
	resp, err := sendRestart(context.Background(), client, "demo", "market.olares", nil)
	if err != nil {
		t.Fatalf("sendRestart: %v", err)
	}
	if resp == nil || !resp.Success {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

// A caller's own deadline still applies.
func TestSendRestartHonoursCallerDeadline(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); server.Close() })

	client := NewMarketClient(server.Client(), server.Client(), &credential.ResolvedProfile{
		MarketURL: server.URL,
		OlaresID:  "alice@olares.com",
	}, "")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := sendRestart(ctx, client, "demo", "market.olares", nil); err == nil {
		t.Fatal("expected the caller's deadline to end the request")
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("request outlived the caller's deadline: %s", elapsed)
	}
}
