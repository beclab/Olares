package sharedreceiver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"strings"
	"sync"
	"time"
)

const streamSocket = adminDir + "/streams.sock"
const streamHeader = "X-Olares-Stream-Binding"

// Only upgraded connections need a lifetime beyond Envoy's request checks.
// A grant survives lease renewal, but never principal or trust replacement.
type streamPolicy struct {
	Until   int64
	Backend int32
	Grants  map[string]string
}

func (b Binding) streamPolicy() streamPolicy {
	p := streamPolicy{Until: b.Until.Unix(), Backend: b.Backend, Grants: map[string]string{}}
	if b.Until.IsZero() {
		return p
	}
	scope, _ := json.Marshal([]any{b.Namespace, b.Application, b.Installation, b.Entry, b.Backend, b.Keys})
	trust := sha256.Sum256(scope)
	for host, v := range b.Hosts {
		p.Grants[host] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%x/%s/%s/%s", trust, host, v.Name, v.UID))))
	}
	return p
}

type stream struct {
	host, grant string
	cancel      context.CancelFunc
}
type downstreamKey struct{}
type streams struct {
	refreshMu     sync.Mutex
	file          os.FileInfo
	path          string
	mu            sync.Mutex
	policy        streamPolicy
	verifiedUntil time.Time
	live          map[*stream]struct{}
}

func (s *streams) update(p streamPolicy, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Unix() >= p.Until || p.Backend < 1 || p.Backend > 65535 {
		p = streamPolicy{}
	}
	s.policy = p
	for c := range s.live {
		if p.Grants[c.host] != c.grant {
			c.cancel()
			delete(s.live, c)
		}
	}
}

// Keep a short, process-local deadline independent of the projected listener.
// A stale ConfigMap alone cannot authorize streams after control-plane loss.
func (s *streams) confirm(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(at)
	s.verifiedUntil = at.Add(30 * time.Second)
}

func (s *streams) expireLocked(now time.Time) {
	if now.Before(s.verifiedUntil) {
		return
	}
	for c := range s.live {
		c.cancel()
		delete(s.live, c)
	}
}

func (s *streams) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	grant := r.Header.Get(streamHeader)
	r.Header.Del(streamHeader)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &stream{strings.ToLower(host), grant, cancel}
	s.refresh()
	s.mu.Lock()
	p := s.policy
	if !time.Now().Before(s.verifiedUntil) || len(r.Header.Values("X-Bfl-User")) != 1 || r.Header.Get("X-Bfl-User") == "" || grant == "" || p.Grants[c.host] != grant || time.Now().Unix() >= p.Until || r.Method != "GET" || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if len(s.live) >= 1024 {
		s.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	s.live[c] = struct{}{}
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.live, c); s.mu.Unlock() }()
	// Also interrupt a blocked downstream write after the HTTP upgrade.
	if conn, ok := r.Context().Value(downstreamKey{}).(net.Conn); ok {
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stop()
	}
	// Keep the original host and path. The destination is always the local
	// backend, independent of request headers and proxy environment variables.
	proxy := httputil.ReverseProxy{Transport: streamTransport, Rewrite: func(req *httputil.ProxyRequest) {
		req.Out.URL.Scheme = "http"
		req.Out.URL.Host = fmt.Sprintf("127.0.0.1:%d", p.Backend)
		req.Out.Host = r.Host
		req.Out.Header.Set("X-Bfl-User", r.Header.Get("X-Bfl-User"))
	}}
	proxy.ServeHTTP(w, r.WithContext(ctx))
}

var streamTransport = &http.Transport{DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, ResponseHeaderTimeout: 15 * time.Second}

func readPolicy(path string) streamPolicy {
	var doc struct {
		Resources []struct {
			Metadata struct {
				Filters struct {
					Policy streamPolicy `json:"olares.streams"`
				} `json:"filter_metadata"`
			}
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &doc) != nil || len(doc.Resources) != 1 {
		return streamPolicy{}
	}
	return doc.Resources[0].Metadata.Filters.Policy
}

// Kubelet atomically switches the projected file. Stat locally and parse only
// a replacement. Expiry is enforced even if the control plane disappears.
func (s *streams) refresh() {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	info, err := os.Stat(s.path)
	if err != nil || s.file == nil || !os.SameFile(s.file, info) || s.file.ModTime() != info.ModTime() {
		p := readPolicy(s.path)
		s.file = info
		if p.Until == 0 {
			s.file = nil
		}
		s.update(p, time.Now())
	} else if s.policy.Until > 0 && time.Now().Unix() >= s.policy.Until {
		s.update(streamPolicy{}, time.Now())
	}
}

func (s *streams) serve(ctx context.Context, socket string) error {
	if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
		return err
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer l.Close()

	defer func() { s.refreshMu.Lock(); s.path = ""; s.update(streamPolicy{}, time.Now()); s.refreshMu.Unlock() }()
	server := http.Server{Handler: s, ConnContext: func(ctx context.Context, c net.Conn) context.Context {
		return context.WithValue(ctx, downstreamKey{}, c)
	}, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	defer server.Close()
	done := make(chan error, 1)
	go func() { done <- server.Serve(l) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		s.refresh()
		s.mu.Lock()
		s.expireLocked(time.Now())
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			return err
		case <-tick.C:
		}
	}
}
