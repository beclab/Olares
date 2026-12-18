package user

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
)

// The node CLI has no Linkerd workload identity. Use the operator's existing
// Kubernetes credentials to reach the provider's loopback listener. The
// provider still authenticates the CLI token and calls Auth over the mesh.
func providerClient(ctx context.Context, k kubernetes.Interface, cfg *rest.Config) (*http.Client, error) {
	d, err := k.AppsV1().Deployments(resetNamespace).Get(ctx, "system-provider", metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if d.UID == "" || d.DeletionTimestamp != nil || d.Spec.Template.Spec.ServiceAccountName != "provider-sa" {
		return nil, errors.New("unexpected reset provider")
	}
	c := resetHTTPClient()
	annotations := d.Spec.Template.Annotations
	if annotations["linkerd.io/inject"] == "" && annotations["config.linkerd.io/default-inbound-policy"] == "" {
		// A pre-Mesh 1.12.9 deployment uses the original Service transport.
		return c, nil
	}
	if annotations["linkerd.io/inject"] != "enabled" || annotations["config.linkerd.io/default-inbound-policy"] != "all-authenticated" || cfg.Insecure {
		return nil, errors.New("invalid provider transport")
	}
	api, _, err := rest.DefaultServerUrlFor(cfg)
	if err != nil || api.Scheme != "https" || api.User != nil {
		return nil, errors.New("provider requires a verified Kubernetes API")
	}
	pods, err := k.CoreV1().Pods(resetNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app=system-provider"})
	if err != nil {
		return nil, err
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		ref := metav1.GetControllerOf(p)
		if ref == nil || ref.Kind != "ReplicaSet" || ref.UID == "" || !readyProvider(p) {
			continue
		}
		rs, err := k.AppsV1().ReplicaSets(resetNamespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		if rs.UID != ref.UID || rs.DeletionTimestamp != nil || !metav1.IsControlledBy(rs, d) {
			continue
		}
		c.Transport = &providerForward{cfg: cfg, target: api.JoinPath("api/v1/namespaces", resetNamespace, "pods", p.Name, "portforward")}
		return c, nil
	}
	return nil, errors.New("no ready meshed reset provider")
}

func readyProvider(p *core.Pod) bool {
	if p.DeletionTimestamp != nil || p.Status.Phase != core.PodRunning || p.Spec.ServiceAccountName != "provider-sa" ||
		p.Labels["linkerd.io/control-plane-ns"] != "os-mesh" {
		return false
	}
	var ready, proxy, provider bool
	for _, v := range p.Status.Conditions {
		if v.Type == core.PodReady {
			ready = v.Status == core.ConditionTrue
		}
	}
	for _, c := range p.Spec.InitContainers {
		proxy = proxy || c.Name == "linkerd-proxy"
	}
	for _, c := range p.Spec.Containers {
		proxy = proxy || c.Name == "linkerd-proxy"
		provider = provider || c.Name == "provider-proxy"
	}
	return ready && proxy && provider
}

type providerForward struct {
	cfg    *rest.Config
	target *url.URL
}

// Forward exactly one HTTP request. No local port, retry or fallback to an
// unauthenticated Service connection. Only the response status is consumed.
func (f *providerForward) RoundTrip(req *http.Request) (*http.Response, error) {
	const port = "28080"
	if req.Body != nil {
		defer req.Body.Close()
	}
	if req.Body == nil || req.Method != http.MethodPost || req.URL.Port() != port {
		return nil, errors.New("unexpected provider request")
	}
	rt, upgrader, err := spdy.RoundTripperFor(f.cfg)
	if err != nil {
		return nil, err
	}
	open, err := http.NewRequestWithContext(req.Context(), http.MethodPost, f.target.String(), nil)
	if err != nil {
		return nil, err
	}
	api := resetHTTPClient()
	api.Transport = rt
	conn, protocol, err := spdy.Negotiate(upgrader, api, open, portforward.PortForwardProtocolV1Name)
	if err != nil {
		return nil, fmt.Errorf("open provider port-forward: %w", err)
	}
	closeConn := sync.OnceFunc(func() { conn.Close() })
	defer closeConn()
	stop := context.AfterFunc(req.Context(), closeConn)
	defer stop()
	if protocol != portforward.PortForwardProtocolV1Name {
		return nil, errors.New("unexpected port-forward protocol")
	}
	headers := http.Header{}
	headers.Set(core.PortHeader, port)
	headers.Set(core.PortForwardRequestIDHeader, "0")
	headers.Set(core.StreamType, core.StreamTypeError)
	failure, err := conn.CreateStream(headers)
	if err != nil {
		return nil, err
	}
	failure.Close()
	headers = headers.Clone()
	headers.Set(core.StreamType, core.StreamTypeData)
	data, err := conn.CreateStream(headers)
	if err != nil {
		return nil, err
	}
	// Request.Write closes the body. Keep the transport responsible for
	// closing the original on every path, including negotiation failures.
	wire := req.Clone(req.Context())
	wire.Body = io.NopCloser(req.Body)
	if err := wire.Write(data); err != nil {
		return nil, errors.New("provider request failed")
	}
	resp, err := http.ReadResponse(bufio.NewReader(io.LimitReader(data, 64<<10)), req)
	if err != nil {
		return nil, errors.New("provider response unavailable")
	}
	closeConn()
	resp.Body.Close()
	return &http.Response{StatusCode: resp.StatusCode, Body: http.NoBody, Request: req}, nil
}
