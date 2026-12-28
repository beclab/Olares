package utils

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
)

func TestCheckConnectivityJudgesTheAnswer(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	for _, tt := range []struct {
		name    string
		handler http.HandlerFunc
		want    Connectivity
	}{
		{"internet", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-NetworkManager-Status", "online")
			w.WriteHeader(http.StatusNoContent)
		}, ConnectivityFull},
		{"empty answer from somebody else", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}, ConnectivityPortal},
		{"sign-in page", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<html>Sign in</html>"))
		}, ConnectivityPortal},
		{"redirect to a sign-in page", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://login.example/", http.StatusFound)
		}, ConnectivityPortal},
		{"broken check address", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, ConnectivityNone},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()
			if got := checkConnectivity(context.Background(), server.URL); got != tt.want {
				t.Fatalf("checkConnectivity() = %v, want %v", got, tt.want)
			}
		})
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	if got := checkConnectivity(context.Background(), "http://"+address); got != ConnectivityNone {
		t.Fatalf("unreachable address = %v, want none", got)
	}
}
