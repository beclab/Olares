package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/credential"
)

// statusOlaresEdgeAuthFailure is the non-standard code the Olares edge
// (Authelia ext-authz through l4-bfl-proxy) returns when an otherwise valid
// request carries a token it no longer accepts. The Factory transport already
// treats it as a refresh trigger; we only need to recognise it when deciding
// who rejected a request.
const statusOlaresEdgeAuthFailure = 459

// routerClient is the transport for Router's own HTTP surface: the
// /console/api management plane, the /v1 data plane, and /healthz. All three
// reach the backend through the app entrance, because Router's frontend image
// reverse-proxies them (deploy/frontend.nginx.conf.template in the router
// repo).
//
// Why not whoami.HTTPClient, which the other command trees share: it reads
// every 401/403 as "this profile's token is stale, run profile login". Router
// answers a perfectly good non-admin session with 403
// forbidden_admin_required — it is an admin-only app — and reporting that as
// a login problem sends the user off to fix something that is not broken. So
// this client tells the two apart by who produced the body: one of Router's
// error envelopes means Router itself judged an authenticated caller, and
// anything else at those statuses is the edge refusing the token, which is
// where credential.FormatHTTPAuthError's login call-to-action belongs.
type routerClient struct {
	hc      *http.Client
	baseURL string

	// console, when set, carries the console plane instead of hc. It is set
	// only inside a pod, where it reaches Router through the Olares edge so
	// that the profile's session becomes X-BFL-USER; see edge.go. The data
	// plane always uses hc.
	console  *http.Client
	olaresID string
	headers  map[string]string

	// writes counts the requests that could have changed something, so a
	// memoized read (see collection in resolve.go) can tell whether its
	// snapshot still describes the deployment. A clone made by withHeader
	// keeps its own count on purpose: a data-plane completion changes nothing
	// the console plane has cached.
	writes int
}

func newRouterClient(hc *http.Client, baseURL, olaresID string) *routerClient {
	return &routerClient{
		hc:       hc,
		baseURL:  strings.TrimRight(baseURL, "/"),
		olaresID: olaresID,
	}
}

// withHeader returns a copy that adds one header to every request. The data
// plane needs an `sk-*` bearer that the management plane must never carry, so
// the two are separate clients over the same session rather than one client
// with a mutable header.
func (c *routerClient) withHeader(name, value string) *routerClient {
	clone := *c
	clone.headers = make(map[string]string, len(c.headers)+1)
	for k, v := range c.headers {
		clone.headers[k] = v
	}
	clone.headers[name] = value
	return &clone
}

// clientFor picks the client that carries a request for path.
func (c *routerClient) clientFor(path string) *http.Client {
	if c.console != nil && !isDataPlanePath(path) {
		return c.console
	}
	return c.hc
}

func (c *routerClient) applyHeaders(req *http.Request) {
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
}

// RouterError is a non-2xx response that carried one of Router's two error
// envelopes. Both nest under "error" and agree on `code` and `message` — the
// console plane adds `details`, the OpenAI-shaped data plane adds `type` and
// `param` — so a single decoder serves the whole surface. The Model Console
// behind a local model uses the same shape and adds `phase`, which is why this
// client serves that host too.
type RouterError struct {
	Method  string
	Path    string
	Status  int
	Code    string
	Type    string
	Message string
	Phase   string
	Body    []byte

	// RetryAfter is what the `Retry-After` header said, zero when it said
	// nothing. It is a header rather than a field of either envelope, so
	// nothing below formatErr can see it and the caller that renders the
	// refusal has to be handed it separately.
	RetryAfter time.Duration
}

func (e *RouterError) Error() string {
	label := e.Code
	if label == "" {
		label = e.Type
	}
	msg := e.Message
	if msg == "" {
		msg = truncate(string(e.Body), 200)
	}
	if strings.TrimSpace(msg) == "" {
		// A status with no body at all. Router's own refusals always carry an
		// envelope, and it passes an upstream's reply through unchanged, so an
		// empty one was written by a proxy on the way rather than by anything
		// that knew what was being asked.
		msg = http.StatusText(e.Status) + ", with an empty response body"
	}
	if p := strings.TrimSpace(e.Phase); p != "" {
		msg += " (phase " + p + ")"
	}
	if label == "" {
		return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.Path, e.Status, msg)
	}
	return fmt.Sprintf("%s %s: HTTP %d (%s): %s%s",
		e.Method, e.Path, e.Status, label, msg, e.recovery())
}

// RouterError classifies itself for clierr.Structured, so a `-o json`
// invocation that fails answers with the same code the human line names in
// parentheses rather than only inside a sentence.

func (e *RouterError) ErrorCode() string {
	if e.Code != "" {
		return e.Code
	}
	return e.Type
}

// Retryable answers only where the status settles it. A `Retry-After`, a 429
// or a 503 are Router saying to come back; a 4xx is a refusal that the same
// request will earn again. The remaining 5xx are genuinely unknown — an
// application that is still loading recovers on its own and one that crashed
// does not, and the status alone does not separate them.
func (e *RouterError) Retryable() *bool {
	yes, no := true, false
	if e.RetryAfter > 0 {
		return &yes
	}
	switch {
	case e.Status == http.StatusTooManyRequests, e.Status == http.StatusServiceUnavailable:
		return &yes
	case e.Status >= 400 && e.Status < 500:
		return &no
	}
	return nil
}

func (e *RouterError) RecoveryAction() string {
	return strings.TrimPrefix(strings.TrimSpace(e.recovery()), "; ")
}

// recovery names the next action for the rejections a caller can actually do
// something about. Everything else reads better without a guess appended.
func (e *RouterError) recovery() string {
	switch e.Code {
	case "forbidden_admin_required":
		return "; Router restricts this to admins — switch with `olares-cli profile use <admin-profile>`"
	case "missing_bfl_user_header":
		if runningInPod() {
			// Inside a pod the console plane is sent to the edge when it can be
			// (edge.go). A request that still arrived without a person was
			// either not rerouted, so it went through the in-cluster gateway,
			// or the edge did not accept the profile's token.
			return "; the request reached Router without an Olares identity — from inside a pod it has to cross the Olares edge with a valid profile: " +
				"check `olares-cli profile list`, or run this from outside Olares"
		}
		return "; the request reached Router without an Olares identity — re-authenticate with `olares-cli profile login`"
	case "invalid_api_key", "key_disabled", "key_expired":
		return "; list and re-issue keys with `olares-cli router key list`"
	case "predefined_models_unknown":
		return "; Router does not say which name it rejected — compare against " +
			"`olares-cli router provider types <vendor> --models`"
	case "provider_models_invalid_mode":
		// The two write routes name their own list in the message, which is
		// the authoritative one. This filter does not, so the copy is worth
		// offering — hedged, because Router's list is the longer of the two
		// whenever they disagree.
		return "; the modes this CLI knows of are " + strings.Join(providerModelModes, ", ") +
			", and Router may have more"
	case "market_app_not_found":
		return "; the Market will not act on this application in its current state — " +
			"`olares-cli market status <app>` says what that state is, and a stopped app has to be resumed first"
	}
	return ""
}

// doJSON sends an optional JSON body and decodes an optional JSON response.
func (c *routerClient) doJSON(ctx context.Context, method, path string, body, out interface{}) error {
	_, err := c.doJSONWithStatus(ctx, method, path, body, out)
	return err
}

// doJSONWithStatus keeps the HTTP status when reading or decoding the response fails.
func (c *routerClient) doJSONWithStatus(ctx context.Context, method, path string, body, out interface{}) (int, error) {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return 0, fmt.Errorf("marshal request body: %w", err)
		}
		reader = bytes.NewReader(buf)
	}
	resp, err := c.do(ctx, method, path, reader, "application/json")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	status := resp.StatusCode
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return status, fmt.Errorf("read %s %s response: %w", method, path, err)
	}
	if status/100 != 2 {
		return status, withRetryAfter(c.formatErr(method, path, status, respBody), resp.Header)
	}
	if out == nil || len(respBody) == 0 {
		return status, nil
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return status, fmt.Errorf("decode %s %s response: %w (body=%s)",
			method, path, err, truncate(string(respBody), 200))
	}
	return status, nil
}

// do issues one request and hands back the live response with its body still
// open, for the callers that stream (install progress, chat completions).
func (c *routerClient) do(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	if method != http.MethodGet {
		c.writes++
	}
	url := c.baseURL + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil && contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	c.applyHeaders(req)

	resp, err := c.clientFor(path).Do(req)
	if err != nil {
		// The Factory transport raises a typed credential error when
		// /api/refresh itself fails; http.Client buries it in a *url.Error,
		// and errors.As walks that chain. Surfacing the typed value keeps the
		// canonical "run profile login" message intact.
		var invalidated *credential.ErrTokenInvalidated
		if errors.As(err, &invalidated) {
			return nil, invalidated
		}
		var notLoggedIn *credential.ErrNotLoggedIn
		if errors.As(err, &notLoggedIn) {
			return nil, notLoggedIn
		}
		// A write that got no answer has two histories the client cannot tell
		// apart, and only one of them makes "try again" the right next step.
		if method != http.MethodGet && reachedRouter(err) {
			return nil, &WriteUncertainError{Method: method, Path: path, Err: err}
		}
		return nil, fmt.Errorf("%s %s: %w", method, url, err)
	}
	return resp, nil
}

// doStream opens a server-sent event stream and hands back the live body. The
// status is checked here rather than by the caller: an error arrives as a JSON
// envelope on the same connection an event stream would have used, and reading
// it as SSE would report a rejection as an empty stream.
func (c *routerClient) doStream(ctx context.Context, path string) (*http.Response, error) {
	fullURL := c.baseURL + path
	req, err := http.NewRequestWithContext(ctx, "GET", fullURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	c.applyHeaders(req)

	resp, err := c.clientFor(path).Do(req)
	if err != nil {
		var invalidated *credential.ErrTokenInvalidated
		if errors.As(err, &invalidated) {
			return nil, invalidated
		}
		var notLoggedIn *credential.ErrNotLoggedIn
		if errors.As(err, &notLoggedIn) {
			return nil, notLoggedIn
		}
		return nil, fmt.Errorf("GET %s: %w", fullURL, err)
	}
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return nil, withRetryAfter(c.formatErr("GET", path, resp.StatusCode, body), resp.Header)
	}
	return resp, nil
}

// withRetryAfter attaches how long the server asked the caller to wait.
//
// Router says "wait a second" two ways that mean different things: a model
// still loading (`model_not_ready`) and one already serving every request it
// was launched to serve (`model_at_capacity`). Both are worth repeating to the
// person waiting, and neither is in the response body.
//
// RFC 9110 allows a date as well as a count of seconds. Router writes seconds;
// a date is parsed anyway because a proxy between here and there may rewrite
// it, and a header nobody can read is the same as no header.
func withRetryAfter(err error, h http.Header) error {
	re := routerErrorOf(err)
	if re == nil {
		return err
	}
	raw := strings.TrimSpace(h.Get("Retry-After"))
	if raw == "" {
		return err
	}
	if secs, cerr := strconv.Atoi(raw); cerr == nil && secs > 0 {
		re.RetryAfter = time.Duration(secs) * time.Second
		return err
	}
	if when, terr := http.ParseTime(raw); terr == nil {
		if d := time.Until(when); d > 0 {
			re.RetryAfter = d.Round(time.Second)
		}
	}
	return err
}

func (c *routerClient) formatErr(method, path string, status int, body []byte) error {
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
			Phase   string `json:"phase"`
		} `json:"error"`
	}
	fromRouter := json.Unmarshal(body, &env) == nil &&
		(env.Error.Message != "" || env.Error.Code != "")

	if !fromRouter {
		switch status {
		case http.StatusUnauthorized, http.StatusForbidden, statusOlaresEdgeAuthFailure:
			// No Router envelope at an auth status: the edge turned the
			// request away before Router ever saw it.
			return credential.FormatHTTPAuthError(status, body, c.olaresID)
		}
		// Still a RouterError, with no code. An unmounted route answers
		// this way — gin's own 404 carries no envelope — and callers that
		// can explain their absence need the status to recognise it.
		return &RouterError{
			Method: method,
			Path:   path,
			Status: status,
			Body:   append([]byte(nil), body...),
		}
	}
	return &RouterError{
		Method:  method,
		Path:    path,
		Status:  status,
		Code:    env.Error.Code,
		Type:    env.Error.Type,
		Message: env.Error.Message,
		Phase:   env.Error.Phase,
		Body:    append([]byte(nil), body...),
	}
}
