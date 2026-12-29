package sharedreceiver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

const (
	ProbeAudience    = "urn:olares:shared-receiver-probe"
	observerImageEnv = "TRAFFIC_SHARED_OBSERVER_IMAGE"
	adminDir         = "/var/run/olares-receiver"
	adminPath        = adminDir + "/admin.sock"
)

func observerEnabled() bool { return os.Getenv(observerImageEnv) != "" }

var errProbe = errors.New("receiver probe failed")

// Never expose Envoy admin on an IP address. Read only the active version
// (not warming, draining or last rejected) on both sides of the probes.
func activeVersion(ctx context.Context, path, version string) error {
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://localhost/config_dump?resource=dynamic_listeners&mask=name,active_state.listener", nil)
	if err != nil {
		return err
	}
	res, err := transport.RoundTrip(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var dump struct {
		Configs []struct {
			Name   string
			Active struct {
				Listener struct {
					Metadata struct {
						Filters map[string]struct{ Digest string } `json:"filter_metadata"`
					}
				}
			} `json:"active_state"`
		}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
	if err != nil || len(data) > 4<<20 || res.StatusCode != 200 || json.Unmarshal(data, &dump) != nil || len(dump.Configs) != 1 || dump.Configs[0].Name != "shared-user" || version == "" || dump.Configs[0].Active.Listener.Metadata.Filters["olares.receiver"].Digest != version {
		return errProbe
	}
	return nil
}

func probeLocal(parent context.Context, path string, listener []byte, token string) error {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	var response struct {
		Version string `json:"version_info"`
	}
	if token == "" || json.Unmarshal(listener, &response) != nil || len(response.Version) != 64 {
		return errProbe
	}
	if err := activeVersion(ctx, path, response.Version); err != nil {
		return err
	}
	transport := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 8192}
	for _, tc := range []struct {
		token  string
		status int
	}{{token, 204}, {"", 401}, {token + "x", 401}} {
		req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:18441/.olares/receiver", nil)
		if err != nil {
			return err
		}
		req.Host = "receiver.invalid"
		if tc.token != "" {
			req.Header.Set("X-Olares-User-Assertion", tc.token)
		}
		res, err := transport.RoundTrip(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != tc.status || (res.Header.Get("X-Olares-Probe") == "verified") != (tc.status == 204) {
			return fmt.Errorf("expected HTTP %d, saw %d: %w", tc.status, res.StatusCode, errProbe)
		}
	}
	return activeVersion(ctx, path, response.Version)
}
