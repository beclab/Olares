package containerd

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/containerd/remotes/docker/auth"
	remoteserrors "github.com/containerd/containerd/remotes/errors"
	"github.com/gofiber/fiber/v2"
	"github.com/pelletier/go-toml"
	cri "k8s.io/cri-api/pkg/apis/runtime/v1"
)

type ProbeOptions struct {
	Target       string `json:"target"`
	UseSavedAuth bool   `json:"use_saved_auth"`
}

func ParseProbeOptions(body []byte) (ProbeOptions, error) {
	opt := ProbeOptions{Target: "all", UseSavedAuth: true}
	if len(bytes.TrimSpace(body)) == 0 {
		return opt, nil
	}
	var fields map[string]json.RawMessage
	invalid := fiber.NewError(400, "expected target (all, upstream or mirrors) and optional boolean use_saved_auth")
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return opt, invalid
	}
	for k, v := range fields {
		if k != "target" && k != "use_saved_auth" || string(v) == "null" {
			return opt, invalid
		}
	}
	if json.Unmarshal(body, &opt) != nil || (opt.Target != "all" && opt.Target != "upstream" && opt.Target != "mirrors") {
		return opt, invalid
	}
	return opt, nil
}

type ProbeResult struct {
	Type       string  `json:"type"`
	Endpoint   string  `json:"endpoint"`
	Reachable  bool    `json:"reachable"`
	HasAuth    bool    `json:"has_auth"`
	AuthStatus string  `json:"auth_status"`
	Stage      string  `json:"stage"`
	HTTPStatus *int    `json:"http_status"`
	DurationMS int64   `json:"duration_ms"`
	ErrorCode  *string `json:"error_code"`
}

// The only permitted targets are existing sources and local CRI discoveries.
// A managed Zot alias must never expose the system pull identity to this flow.
func KnownRegistry(ctx context.Context, name string) error {
	if err := validateRegistryName(name); err != nil {
		return err
	}
	raw, err := readMirrorFile(registryHostsPath(name))
	if err != nil {
		return fiber.NewError(500, "cannot read image source")
	}
	if raw != nil {
		if bytes.HasPrefix(raw, []byte(zotHostsMarker)) {
			return fiber.NewError(409, "registry managed by Olares")
		}
		return nil
	}
	service, err := NewCRIImageService()
	if err != nil {
		return fiber.NewError(500, "cannot discover image sources")
	}
	images, err := service.ListImages(ctx, &cri.ImageFilter{})
	if err != nil {
		return fiber.NewError(500, "cannot discover image sources")
	}
	for _, img := range images {
		if slices.Contains(imageRegistries(img), name) {
			return nil
		}
	}
	return fiber.NewError(404, "unknown image source")
}

type probeTarget struct {
	kind          string
	endpoint      string
	url           *url.URL
	config        *tls.Config
	authorization string
	problem       string
}

func savedHeader(tree *toml.Tree) string {
	if tree == nil {
		return ""
	}
	switch value := tree.GetPath([]string{"header", "Authorization"}).(type) {
	case string:
		return value
	case []string:
		if len(value) > 0 {
			return value[0]
		}
	case []any:
		if len(value) > 0 {
			s, _ := value[0].(string)
			return s
		}
	}
	return ""
}

func buildTarget(registry, kind, endpoint string, tree *toml.Tree, skip bool) probeTarget {
	t := probeTarget{kind: kind, endpoint: publicRegistryURL(endpoint), authorization: savedHeader(tree)}
	u, err := url.Parse(endpoint)
	if err != nil || t.endpoint == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		t.problem = "untrusted_target"
		return t
	}
	if kind == "upstream" {
		expected, _ := url.Parse(canonicalServer(registry))
		if !strings.EqualFold(u.Host, expected.Host) {
			t.problem = "untrusted_target"
			return t
		}
		if host, ok := tree.GetPath([]string{"host", endpoint}).(*toml.Tree); ok && savedHeader(host) != "" {
			t.authorization = savedHeader(host)
		}
	} else {
		// A mirror has its own TLS and auth settings. Never inherit root headers.
		skip, _ = tree.Get("skip_verify").(bool)
		if u.Host != registry {
			u.RawQuery = url.Values{"ns": {registry}}.Encode()
		}
	}
	t.config, err = registryAuthTLS(registry, tree, &RegistryConfig{Server: endpoint, SkipVerify: skip})
	if err != nil {
		t.problem = "tls_config_invalid"
		return t
	}
	override, _ := tree.Get("override_path").(bool)
	u.Path = path.Clean("/" + strings.TrimPrefix(u.Path, "/"))
	if !override && !strings.HasSuffix(u.Path, "/v2") {
		u.Path = path.Join(u.Path, "v2")
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/"
	t.url = u
	return t
}

func probeSnapshot(name string, opt ProbeOptions) ([]probeTarget, error) {
	registryConfigMu.Lock()
	defer registryConfigMu.Unlock()
	data, err := readMirrorFile(registryHostsPath(name))
	if err != nil {
		return nil, fiber.NewError(500, "cannot read image source")
	}
	if bytes.HasPrefix(data, []byte(zotHostsMarker)) {
		return nil, fiber.NewError(409, "registry managed by Olares")
	}
	tree, err := toml.LoadBytes(data)
	if err != nil {
		return nil, fiber.NewError(500, "invalid image source configuration")
	}
	mirrors, err := parseHostsTOMLMirrors(data)
	if err != nil {
		return nil, fiber.NewError(500, "invalid mirror configuration")
	}
	view := registryConfigView(name, tree, mirrors)
	var targets []probeTarget
	if opt.Target != "mirrors" {
		targets = append(targets, buildTarget(name, "upstream", view.Server, tree, view.SkipVerify))
	}
	if opt.Target != "upstream" {
		for _, ep := range mirrors {
			if ep == view.Server {
				continue
			}
			host, ok := tree.GetPath([]string{"host", ep}).(*toml.Tree)
			if !ok {
				return nil, fiber.NewError(500, "invalid mirror configuration")
			}
			targets = append(targets, buildTarget(name, "mirror", ep, host, false))
		}
	}
	return targets, nil
}

func TestRegistry(ctx context.Context, name string, opt ProbeOptions) ([]ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := KnownRegistry(ctx, name); err != nil {
		return nil, err
	}
	targets, err := probeSnapshot(name, opt)
	if err != nil {
		return nil, err
	}
	return runProbes(ctx, targets, opt.UseSavedAuth, probeClient), nil
}

type probeClientFunc func(*tls.Config) *http.Client

func runProbes(ctx context.Context, targets []probeTarget, useAuth bool, client probeClientFunc) []ProbeResult {
	results := make([]ProbeResult, len(targets))
	var wg sync.WaitGroup
	jobs := make(chan int)
	for range min(4, len(targets)) {
		wg.Go(func() {
			for i := range jobs {
				results[i] = probeOne(ctx, targets[i], useAuth, client)
			}
		})
	}
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}

var errUntrusted = errors.New("untrusted registry address")

// Dial exactly the checked address. LAN registries are allowed, but a local
// service or link-local metadata endpoint is never a registry probe target.
func probeDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errUntrusted
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var last error = errUntrusted
	for _, addr := range ips {
		ip := addr.IP
		if !ip.IsGlobalUnicast() || ip.String() == "100.100.100.200" {
			continue
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

func probeClient(cfg *tls.Config) *http.Client {
	return &http.Client{
		Transport:     &http.Transport{TLSClientConfig: cfg, DialContext: probeDial, MaxResponseHeaderBytes: 64 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func probeFailure(err error) string {
	var dns *net.DNSError
	var network net.Error
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	switch {
	case errors.Is(err, errUntrusted):
		return "untrusted_target"
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &dns):
		return "dns_failed"
	case errors.As(err, &cert) || errors.As(err, &record) || strings.Contains(err.Error(), "tls:"):
		return "tls_failed"
	default:
		return "connect_failed"
	}
}

func probeStatus(status int) string {
	switch {
	case status == 403:
		return "access_denied"
	case status == 429:
		return "rate_limited"
	case status >= 500:
		return "upstream_error"
	default:
		return "invalid_registry_response"
	}
}

func (r *ProbeResult) fail(code string) { r.ErrorCode = &code }

func (r *ProbeResult) request(ctx context.Context, client *http.Client, target, header string) (http.Header, bool) {
	r.HTTPStatus = nil
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		r.fail("untrusted_target")
		return nil, false
	}
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	resp, err := client.Do(req)
	if err != nil {
		r.fail(probeFailure(err))
		return nil, false
	}
	defer resp.Body.Close()
	r.Reachable = true
	r.HTTPStatus = &resp.StatusCode
	switch resp.StatusCode {
	case 401:
		return resp.Header, false
	case 200:
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
		if err != nil {
			r.fail(probeFailure(err))
			return nil, false
		}
		body = bytes.TrimSpace(body)
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") ||
			(len(body) > 0 && (body[0] != '{' || !json.Valid(body))) {
			r.fail("invalid_registry_response")
			return nil, false
		}
		return nil, true
	default:
		r.fail(probeStatus(resp.StatusCode))
		return nil, false
	}
}

// Bearer services on other origins need an explicit trust relationship.
func trustedRealm(server, realm *url.URL) bool {
	return realm != nil && realm.Scheme == "https" && realm.User == nil && realm.Fragment == "" &&
		(strings.EqualFold(server.Host, realm.Host) || server.Host == "registry-1.docker.io" && realm.Host == "auth.docker.io")
}

func (r *ProbeResult) bearer(ctx context.Context, client *http.Client, t probeTarget, challenge auth.Challenge) string {
	user, pass, ok := (&http.Request{Header: http.Header{"Authorization": {t.authorization}}}).BasicAuth()
	if !ok || user == "" || pass == "" {
		r.fail("auth_unsupported")
		return ""
	}
	opt, err := auth.GenerateTokenOptions(ctx, t.url.Host, user, pass, challenge)
	if err != nil {
		r.fail("auth_unsupported")
		return ""
	}
	realm, err := url.Parse(opt.Realm)
	if err != nil || !trustedRealm(t.url, realm) {
		r.fail("untrusted_target")
		return ""
	}
	r.Stage = "token"
	r.HTTPStatus = nil
	token, err := auth.FetchToken(ctx, client, nil, opt)
	if err != nil {
		var status remoteserrors.ErrUnexpectedStatus
		if errors.As(err, &status) {
			r.HTTPStatus = &status.StatusCode
			switch status.StatusCode {
			case 401:
				r.AuthStatus = "rejected"
				r.fail("auth_rejected")
			case 403, 429:
				r.fail(probeStatus(status.StatusCode))
			default:
				r.fail("auth_service_failed")
			}
		} else if code := probeFailure(err); code != "connect_failed" {
			r.fail(code)
		} else {
			r.fail("auth_service_failed")
		}
		return ""
	}
	return "Bearer " + token.Token
}

func probeOne(ctx context.Context, t probeTarget, useAuth bool, newClient probeClientFunc) (r ProbeResult) {
	start := time.Now()
	defer func() { r.DurationMS = time.Since(start).Milliseconds() }()
	r = ProbeResult{Type: t.kind, Endpoint: t.endpoint, Stage: "probe", HasAuth: t.authorization != "", AuthStatus: "not_configured"}
	if r.HasAuth {
		r.AuthStatus = "not_verified"
	}
	if ctx.Err() != nil {
		r.fail("timeout")
		return
	}
	if t.problem != "" {
		r.fail(t.problem)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := newClient(t.config)
	defer client.CloseIdleConnections()
	headers, ok := r.request(ctx, client, t.url.String(), "")
	if ok || r.ErrorCode != nil {
		return
	}
	if !useAuth || !r.HasAuth {
		r.fail("auth_required")
		return
	}
	if t.url.Scheme != "https" {
		r.fail("untrusted_target")
		return
	}
	if t.config.InsecureSkipVerify {
		strict := t.config.Clone()
		strict.InsecureSkipVerify = false
		client = newClient(strict)
		defer client.CloseIdleConnections()
		headers, ok = r.request(ctx, client, t.url.String(), "")
		if ok {
			return
		}
		if r.ErrorCode != nil {
			r.fail("untrusted_target")
			return
		}
	}
	var basic bool
	var header string
	for _, ch := range auth.ParseAuthHeader(headers) {
		if ch.Scheme == auth.BasicAuth {
			basic = true
		}
		if ch.Scheme == auth.BearerAuth {
			header = r.bearer(ctx, client, t, ch)
			break
		}
	}
	if r.ErrorCode != nil {
		return
	}
	bearer := header != ""
	if !bearer {
		if !basic || !strings.HasPrefix(t.authorization, "Basic ") {
			r.fail("auth_unsupported")
			return
		}
		header = t.authorization
	}
	r.Stage = "verify"
	_, ok = r.request(ctx, client, t.url.String(), header)
	if ok {
		r.AuthStatus = "verified"
	} else if r.ErrorCode == nil {
		if bearer {
			r.fail("token_rejected")
		} else {
			r.AuthStatus = "rejected"
			r.fail("auth_rejected")
		}
	}
	return
}
