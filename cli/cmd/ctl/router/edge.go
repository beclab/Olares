package router

// Reaching Router's console plane from inside a pod.
//
// The console plane runs on the profile's session: the Olares edge (Authelia
// behind l4-bfl-proxy) checks the token and stamps the person it belongs to
// into X-BFL-USER, and that header is the only identity /console/api accepts.
// From a laptop every request crosses the edge, so there is nothing to do.
//
// Inside an application pod there is. CoreDNS answers a Shared entrance such
// as Router's with the in-cluster app gateway, and the pod's mesh-in agent
// sends the request there with the application's caller JWT. Since #4212
// (main) and #4359 (release-1.12.8) the gateway writes the verified viewer to
// X-CALLER-USER instead of X-BFL-USER, so that an application calling on
// someone's behalf is no longer presented as the person themselves. The
// profile token this tree sends is not read on that path at all, and Router
// answers `missing_bfl_user_header`.
//
// A person's identity on this platform is what the edge says it is, and the
// profile in the pod is that person's credential — logged in by hand, or
// mounted by `permission.loginOlaresCLI`. So the console plane is sent to the
// edge, which is already where every other command tree goes from a pod: the
// Desktop host resolves to l4-bfl-proxy there. Only the connection's address
// changes; the URL, the SNI and the Host header still name Router, which is
// how l4-bfl-proxy routes it.
//
// The data plane is left alone. A keyless /v1 call from a pod is meant to
// arrive as the application (see dataplane.go), and that is what the gateway
// path gives it.

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/cmdutil"
	"github.com/beclab/Olares/cli/pkg/credential"
)

// runningInPod reports whether this process runs in a Kubernetes pod. The
// kubelet sets KUBERNETES_SERVICE_HOST in every container; a variable rather
// than a function so tests can pin it.
var runningInPod = func() bool {
	return strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST")) != ""
}

// lookupHost resolves a name the way the dialer would. A variable so tests can
// answer for names that do not exist.
var lookupHost = net.DefaultResolver.LookupHost

// edgeDialTimeout bounds one attempt at the edge.
const edgeDialTimeout = 5 * time.Second

// consoleEdgeDialer returns a dialer that connects Router's host to the edge,
// or nil when there is nothing to reroute: outside a pod, when either host
// does not resolve, or when Router already resolves to the edge.
func consoleEdgeDialer(ctx context.Context, desktopURL, routerBaseURL string) cmdutil.DialFunc {
	if !runningInPod() {
		return nil
	}
	routerHost := hostOf(routerBaseURL)
	edgeHost := hostOf(desktopURL)
	if routerHost == "" || edgeHost == "" || strings.EqualFold(routerHost, edgeHost) {
		return nil
	}
	edgeAddrs, err := lookupHost(ctx, edgeHost)
	if err != nil || len(edgeAddrs) == 0 {
		return nil
	}
	if routerAddrs, err := lookupHost(ctx, routerHost); err == nil && overlaps(edgeAddrs, routerAddrs) {
		return nil
	}

	ordinary := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	toEdge := &net.Dialer{Timeout: edgeDialTimeout, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || !strings.EqualFold(host, routerHost) {
			return ordinary.DialContext(ctx, network, addr)
		}
		// No fallback to the ordinary connection: http.Transport pools
		// connections by host, so one dialed to the in-cluster gateway would
		// carry every later console request of the command.
		var lastErr error
		for _, ip := range edgeAddrs {
			conn, err := toEdge.DialContext(ctx, network, net.JoinHostPort(ip, port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

// edgeRoutingFactory is the part of cmdutil.Factory the reroute needs.
type edgeRoutingFactory interface {
	HTTPClientDialing(ctx context.Context, dial cmdutil.DialFunc, timeout time.Duration) (*http.Client, error)
}

// routeConsoleViaEdge points rc's console-plane requests at the edge when this
// process runs in a pod where Router's host does not resolve there. It leaves
// rc untouched otherwise.
func routeConsoleViaEdge(ctx context.Context, f edgeRoutingFactory, rp *credential.ResolvedProfile, rc *routerClient) error {
	if f == nil || rp == nil || rc == nil {
		return nil
	}
	dial := consoleEdgeDialer(ctx, rp.DesktopURL, rc.baseURL)
	if dial == nil {
		return nil
	}
	var timeout time.Duration
	if rc.hc != nil {
		timeout = rc.hc.Timeout
	}
	hc, err := f.HTTPClientDialing(ctx, dial, timeout)
	if err != nil {
		return err
	}
	rc.console = hc
	return nil
}

func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func overlaps(a, b []string) bool {
	seen := make(map[string]struct{}, len(a))
	for _, s := range a {
		seen[s] = struct{}{}
	}
	for _, s := range b {
		if _, ok := seen[s]; ok {
			return true
		}
	}
	return false
}
