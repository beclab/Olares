package router

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// pinPod fixes runningInPod for one test.
func pinPod(t *testing.T, inPod bool) {
	t.Helper()
	prev := runningInPod
	runningInPod = func() bool { return inPod }
	t.Cleanup(func() { runningInPod = prev })
}

// pinLookup answers name resolution from a table for one test.
func pinLookup(t *testing.T, table map[string][]string) {
	t.Helper()
	prev := lookupHost
	lookupHost = func(_ context.Context, host string) ([]string, error) {
		if addrs, ok := table[host]; ok {
			return addrs, nil
		}
		return nil, fmt.Errorf("no such host %q", host)
	}
	t.Cleanup(func() { lookupHost = prev })
}

// listen accepts connections and reports each one on the returned channel.
func listen(t *testing.T) (port string, accepted <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ch := make(chan struct{}, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			ch <- struct{}{}
			_ = conn.Close()
		}
	}()
	_, port, _ = net.SplitHostPort(ln.Addr().String())
	return port, ch
}

func expectAccepted(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s: no connection arrived", what)
	}
}

func TestOutsideAPodTheConsolePlaneIsNotRerouted(t *testing.T) {
	pinPod(t, false)
	pinLookup(t, map[string][]string{
		"desktop.alice.olares.com": {"192.0.2.10"},
		"router.alice.olares.com":  {"10.233.43.112"},
	})
	if d := consoleEdgeDialer(context.Background(), "https://desktop.alice.olares.com", "https://router.alice.olares.com"); d != nil {
		t.Fatal("a process outside a pod already crosses the edge; it must not be rerouted")
	}
}

func TestNothingIsReroutedWhenRouterAlreadyResolvesToTheEdge(t *testing.T) {
	pinPod(t, true)
	pinLookup(t, map[string][]string{
		"desktop.alice.olares.com": {"192.0.2.10"},
		"router.alice.olares.com":  {"192.0.2.10"},
	})
	if d := consoleEdgeDialer(context.Background(), "https://desktop.alice.olares.com", "https://router.alice.olares.com"); d != nil {
		t.Fatal("Router already resolves to the edge; there is nothing to reroute")
	}
}

func TestNothingIsReroutedWhenTheEdgeDoesNotResolve(t *testing.T) {
	pinPod(t, true)
	pinLookup(t, map[string][]string{
		"router.alice.olares.com": {"10.233.43.112"},
	})
	if d := consoleEdgeDialer(context.Background(), "https://desktop.alice.olares.com", "https://router.alice.olares.com"); d != nil {
		t.Fatal("without an edge address the ordinary connection is the only one there is")
	}
}

func TestInAPodRoutersHostIsDialedAtTheEdgeAndOtherHostsAreNot(t *testing.T) {
	pinPod(t, true)
	edgePort, atEdge := listen(t)
	otherPort, atOther := listen(t)
	if edgePort == otherPort {
		t.Fatal("test setup: the two listeners share a port")
	}
	pinLookup(t, map[string][]string{
		"desktop.alice.olares.com": {"127.0.0.1"},
		// TEST-NET-1: never dialed if the reroute works.
		"router.alice.olares.com": {"192.0.2.1"},
	})
	dial := consoleEdgeDialer(context.Background(), "https://desktop.alice.olares.com", "https://router.alice.olares.com")
	if dial == nil {
		t.Fatal("in a pod, with Router resolving away from the edge, the console plane must be rerouted")
	}

	conn, err := dial(context.Background(), "tcp", net.JoinHostPort("router.alice.olares.com", edgePort))
	if err != nil {
		t.Fatalf("dial Router's host: %v", err)
	}
	_ = conn.Close()
	expectAccepted(t, atEdge, "Router's host")

	conn, err = dial(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", otherPort))
	if err != nil {
		t.Fatalf("dial another address: %v", err)
	}
	_ = conn.Close()
	expectAccepted(t, atOther, "another address")
}

func TestAnUnreachableEdgeIsAnErrorRatherThanAConnectionElsewhere(t *testing.T) {
	pinPod(t, true)
	// The ordinary dial of Router's host would land on this listener.
	port, _ := listen(t)
	pinLookup(t, map[string][]string{
		// The listener is bound to 127.0.0.1 only, so the same port on the
		// IPv6 loopback is refused at once (or cannot be assigned at all
		// where IPv6 is off). Either way no name is resolved.
		"desktop.alice.olares.com": {"::1"},
		"127.0.0.1":                {"127.0.0.1"},
	})
	dial := consoleEdgeDialer(context.Background(), "https://desktop.alice.olares.com", "https://127.0.0.1")
	if dial == nil {
		t.Fatal("expected a rerouting dialer")
	}
	conn, err := dial(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", port))
	if err == nil {
		_ = conn.Close()
		t.Fatal("a failed edge dial must be an error: a connection elsewhere would be pooled for every later console request")
	}
}

// recordingTransport answers every request with an empty JSON object and
// remembers the paths it carried.
type recordingTransport struct{ paths []string }

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.paths = append(r.paths, req.URL.Path)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader("{}")),
		Request:    req,
	}, nil
}

func TestTheConsoleClientCarriesTheConsolePlaneAndNeverTheDataPlane(t *testing.T) {
	platform := &recordingTransport{}
	edge := &recordingTransport{}
	rc := newRouterClient(&http.Client{Transport: platform}, "https://router.alice.olares.com", "alice@olares.com")
	rc.console = &http.Client{Transport: edge}

	ctx := context.Background()
	if err := rc.doJSON(ctx, "GET", epSpendSummary, nil, nil); err != nil {
		t.Fatalf("console request: %v", err)
	}
	if err := rc.doJSON(ctx, "GET", dataPlaneAPI+"/models", nil, nil); err != nil {
		t.Fatalf("data-plane request: %v", err)
	}
	// A key-bearing clone must keep the same split.
	if err := rc.withHeader("Authorization", "Bearer sk-test").doJSON(ctx, "GET", dataPlaneAPI+"/models", nil, nil); err != nil {
		t.Fatalf("keyed data-plane request: %v", err)
	}

	if got := strings.Join(edge.paths, ","); got != epSpendSummary {
		t.Fatalf("edge client carried %q, want only %q", got, epSpendSummary)
	}
	if got := strings.Join(platform.paths, ","); got != dataPlaneAPI+"/models,"+dataPlaneAPI+"/models" {
		t.Fatalf("platform client carried %q, want only the two /v1 requests", got)
	}
}

func TestWithoutAConsoleClientEverythingGoesTheOrdinaryWay(t *testing.T) {
	platform := &recordingTransport{}
	rc := newRouterClient(&http.Client{Transport: platform}, "https://router.alice.olares.com", "alice@olares.com")
	if err := rc.doJSON(context.Background(), "GET", epSpendSummary, nil, nil); err != nil {
		t.Fatalf("console request: %v", err)
	}
	if len(platform.paths) != 1 {
		t.Fatalf("ordinary client carried %v", platform.paths)
	}
}

func TestAMissingIdentityInAPodIsNotBlamedOnTheLogin(t *testing.T) {
	e := &RouterError{Method: "GET", Path: epSpendSummary, Status: http.StatusUnauthorized, Code: "missing_bfl_user_header"}

	pinPod(t, true)
	inPod := e.RecoveryAction()
	if strings.Contains(inPod, "re-authenticate") {
		t.Fatalf("in a pod the advice must not be a bare re-login: %q", inPod)
	}
	if !strings.Contains(inPod, "edge") || !strings.Contains(inPod, "outside Olares") {
		t.Fatalf("in a pod the advice should name the edge and the way around it: %q", inPod)
	}

	pinPod(t, false)
	if outside := e.RecoveryAction(); !strings.Contains(outside, "olares-cli profile login") {
		t.Fatalf("outside a pod the advice is still to log in again: %q", outside)
	}
}
