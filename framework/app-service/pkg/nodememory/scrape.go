package nodememory

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	streamprotocol "k8s.io/apimachinery/pkg/util/portforward"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/websocket"
)

// The exporter listens on the pod's loopback. Its public RBAC proxy has a
// per-pod self-signed certificate. Read loopback through an authenticated
// Kubernetes port-forward without exposing a listener or sending a bearer
// token to an unverified endpoint.
func scrape(ctx context.Context, cfg *rest.Config, podURL *url.URL) (Memory, error) {
	// client-go stores the negotiated connection on the round tripper itself.
	// Concurrent node probes must have separate connection holders.
	rt, holder, err := websocket.RoundTripperFor(cfg)
	if err != nil {
		return Memory{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, podURL.String(), nil)
	if err != nil {
		return Memory{}, err
	}
	ws, err := websocket.Negotiate(rt, holder, request, streamprotocol.WebsocketsSPDYTunnelingPortForwardV1)
	if err != nil {
		return Memory{}, err
	}
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	conn, err := spdy.NewClientConnection(portforward.NewTunnelingConnection("node-exporter", ws))
	if err != nil {
		return Memory{}, err
	}
	defer conn.Close()

	headers := http.Header{}
	headers.Set(corev1.PortHeader, "9100")
	headers.Set(corev1.PortForwardRequestIDHeader, "0")
	headers.Set(corev1.StreamType, corev1.StreamTypeError)
	errorStream, err := conn.CreateStream(headers)
	if err != nil {
		return Memory{}, err
	}
	defer errorStream.Reset()
	if err := errorStream.Close(); err != nil {
		return Memory{}, err
	}
	headers.Set(corev1.StreamType, corev1.StreamTypeData)
	stream, err := conn.CreateStream(headers)
	if err != nil {
		return Memory{}, err
	}
	defer stream.Reset()
	get, err := http.NewRequest(http.MethodGet, "http://localhost:9100/metrics?collect%5B%5D=meminfo", nil)
	if err != nil {
		return Memory{}, err
	}
	get.Close = true
	if err := get.Write(stream); err != nil {
		return Memory{}, err
	}
	response, err := http.ReadResponse(bufio.NewReader(stream), get)
	if err != nil {
		return Memory{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Memory{}, fmt.Errorf("exporter returned %s", response.Status)
	}
	body := &io.LimitedReader{R: response.Body, N: 1 << 20}
	m, err := parseMemory(body)
	if body.N == 0 {
		return Memory{}, fmt.Errorf("exporter response exceeds 1 MiB")
	}
	return m, err
}
