package admission

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// Server serves admission independently of the application API and its controllers.
type Server struct {
	ReportHandler                            http.Handler
	Address, ProbeAddress, CertFile, KeyFile string
	Handler                                  http.Handler
	DrainDelay                               time.Duration
	// OnStarted registers webhooks after the TLS listener starts and before readiness.
	OnStarted func(context.Context) error
	ready     atomic.Bool
}

func (s *Server) Ready() bool { return s.ready.Load() }

func (s *Server) Run(ctx context.Context) error {
	cert, err := tls.LoadX509KeyPair(s.CertFile, s.KeyFile)
	if err != nil {
		return fmt.Errorf("load admission TLS: %w", err)
	}
	listener, err := net.Listen("tcp", s.Address)
	if err != nil {
		return err
	}
	defer listener.Close()
	probeListener, err := net.Listen("tcp", s.ProbeAddress)
	if err != nil {
		return err
	}
	defer probeListener.Close()
	server := &http.Server{Handler: s.Handler, ReadHeaderTimeout: 10 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !s.Ready() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	// Share the health listener, never the privileged admission mux.
	if s.ReportHandler != nil {
		mux.Handle("POST /app-service/v1/receiver/observe", s.ReportHandler)
	}
	probes := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 6 * time.Second, WriteTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, TLSConfig: server.TLSConfig.Clone()}
	errorsCh := make(chan error, 2)
	go func() { errorsCh <- server.ServeTLS(listener, "", "") }()
	go func() { errorsCh <- probes.ServeTLS(probeListener, "", "") }()
	serverCtx, stopServer := context.WithCancel(ctx)
	defer stopServer()
	started := make(chan error, 1)
	go func() {
		if s.OnStarted != nil {
			started <- s.OnStarted(serverCtx)
		} else {
			started <- nil
		}
	}()
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errorsCh:
	case serveErr = <-started:
		if serveErr == nil && ctx.Err() == nil {
			s.ready.Store(true)
			select {
			case <-ctx.Done():
			case serveErr = <-errorsCh:
			}
		}
	}
	stopServer()
	if ctx.Err() != nil && errors.Is(serveErr, ctx.Err()) {
		serveErr = nil
	}
	s.ready.Store(false)
	// Allow EndpointSlice/kube-proxy changes to propagate while still serving in-flight and stale-endpoint requests.
	if serveErr == nil && s.DrainDelay > 0 {
		timer := time.NewTimer(s.DrainDelay)
		<-timer.C
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	shutdownErr := server.Shutdown(shutdownCtx)
	shutdownErr = errors.Join(shutdownErr, probes.Shutdown(shutdownCtx))
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	return shutdownErr
}
