package admission

import (
	"crypto/tls"
	"crypto/x509"
	"github.com/beclab/Olares/framework/app-service/internal/testutil"
	"net"
	"os"
	"path/filepath"
	"time"

	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/webhook"
	admissionv1 "k8s.io/api/admission/v1"
)

func TestAdmissionRoutesRejectNilRequestWithoutSideEffects(t *testing.T) {
	handler := Routes(&Handler{sidecarWebhook: &webhook.Webhook{}})
	paths := []string{"access/validate", "sandbox/inject", "appns/validate", "tls-replica-mount/validate", "runasuser/inject", "clicredential/inject", "workflow/inject", "workflow/validate", "gpulimit/inject", "app-label/inject", "macvlan-init/inject", "macvlan-init/validate", "podarch/inject", "provider-registry/validate", "user/validate", "applicationmanager/validate"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/app-service/v1/"+path, strings.NewReader(`{"apiVersion":"admission.k8s.io/v1","kind":"AdmissionReview"}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("status=%d: %s", response.Code, response.Body)
			}
			var review admissionv1.AdmissionReview
			if err := json.Unmarshal(response.Body.Bytes(), &review); err != nil {
				t.Fatal(err)
			}
			if review.Response == nil || review.Response.Allowed {
				t.Fatalf("nil request did not produce a denial: %+v", review)
			}
		})
	}
}
func TestMissingTLSCertificateNeverBecomesReady(t *testing.T) {
	s := &Server{Address: "127.0.0.1:0", ProbeAddress: "127.0.0.1:0", CertFile: "missing.crt", KeyFile: "missing.key"}
	if err := s.Run(context.Background()); err == nil {
		t.Fatal("missing certificate accepted")
	}
	if s.Ready() {
		t.Fatal("invalid TLS server became ready")
	}
}

func TestTLSServerHandlesAdmissionAndDrains(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	data, err := testutil.Generate("os-framework", "app-admission")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for key, data := range data {
		if err := os.WriteFile(filepath.Join(dir, key), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	reserve, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserve.Addr().String()
	reserve.Close()
	s := &Server{Address: address, ProbeAddress: "127.0.0.1:0", CertFile: filepath.Join(dir, "server.crt"), KeyFile: filepath.Join(dir, "server.key"), Handler: Routes(&Handler{sidecarWebhook: &webhook.Webhook{}}), DrainDelay: 10 * time.Millisecond}
	registrationStarted := make(chan struct{})
	allowRegistration := make(chan struct{})
	s.OnStarted = func(ctx context.Context) error {
		close(registrationStarted)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-allowRegistration:
			return nil
		}
	}
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	select {
	case <-registrationStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("startup registration did not run")
	}
	if s.Ready() {
		t.Fatal("server became ready before registration completed")
	}
	close(allowRegistration)
	deadline := time.Now().Add(5 * time.Second)
	for !s.Ready() {
		select {
		case err := <-done:
			t.Fatalf("server stopped: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("server did not become ready")
		}
		time.Sleep(time.Millisecond)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(data["ca.crt"])
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "app-admission.os-framework.svc", MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	c := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	response, err := c.Post("https://"+address+"/app-service/v1/applicationmanager/validate", "application/json", strings.NewReader(`{"apiVersion":"admission.k8s.io/v1","kind":"AdmissionReview","request":{"uid":"test-uid","operation":"DELETE","oldObject":{"metadata":{"name":"test"},"status":{"state":"running"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var review admissionv1.AdmissionReview
	err = json.NewDecoder(response.Body).Decode(&review)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || review.Response == nil || review.Response.UID != "test-uid" {
		t.Fatalf("bad TLS admission response: status=%d review=%+v", response.StatusCode, review)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not drain")
	}
	if s.Ready() {
		t.Fatal("stopped server remains ready")
	}
	registrationFailure := errors.New("registration denied")
	s.OnStarted = func(context.Context) error { return registrationFailure }
	if err := s.Run(context.Background()); !errors.Is(err, registrationFailure) {
		t.Fatalf("startup error was not propagated: %v", err)
	}
	if s.Ready() {
		t.Fatal("failed startup became ready")
	}
}
