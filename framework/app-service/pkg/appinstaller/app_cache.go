package appinstaller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"

	"k8s.io/klog/v2"
)

// appCacheDeleter calls the Files app-cache delete endpoint, which fans the
// delete out to every node and reports per-node results.
type appCacheDeleter struct {
	URL       string
	TokenPath string
	Client    *http.Client
	// Backoff holds the waits between attempts; attempts = len(Backoff)+1.
	Backoff []time.Duration
}

func newAppCacheDeleter() *appCacheDeleter {
	return &appCacheDeleter{
		URL:       constants.AppCacheDeleteURL,
		TokenPath: constants.NoderouteTokenPath,
		Client: &http.Client{
			Timeout:       65 * time.Second, // Files allows 60s for the entire fan-out.
			Transport:     &http.Transport{DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Backoff: []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second},
	}
}

// cacheDeleterFactory is swapped in tests.
var cacheDeleterFactory = newAppCacheDeleter

type appCacheDeleteRequest struct {
	User string   `json:"user"`
	Dirs []string `json:"dirs"`
}

// appCacheNodeResult is one node's outcome as reported by Files.
type appCacheNodeResult struct {
	Node   string `json:"node"`
	Status string `json:"status"`
}

type appCacheDeleteResponse struct {
	Nodes []appCacheNodeResult `json:"nodes"`
}

// appCacheDeleteError is the final failure after retries. Nodes lists the
// nodes that did not report "deleted" on the last attempt (empty when the
// failure was not a per-node one, e.g. network or 4xx).
type appCacheDeleteError struct {
	Status int
	Nodes  []appCacheNodeResult
	Err    error
}

func (e *appCacheDeleteError) Error() string {
	var b strings.Builder
	if e.Status != 0 {
		fmt.Fprintf(&b, "status %d", e.Status)
	}
	if e.Err != nil {
		if b.Len() > 0 {
			b.WriteString(": ")
		}
		b.WriteString(e.Err.Error())
	}
	if len(e.Nodes) > 0 {
		parts := make([]string, 0, len(e.Nodes))
		for _, n := range e.Nodes {
			parts = append(parts, n.Node+"="+n.Status)
		}
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		b.WriteString("failed nodes: " + strings.Join(parts, ", "))
	}
	return b.String()
}

// normalizeCacheDirs turns dir names into bare one-level names, dropping
// empties and duplicates.
func normalizeCacheDirs(dirs []string) []string {
	out := make([]string, 0, len(dirs))
	seen := make(map[string]struct{}, len(dirs))
	for _, d := range dirs {
		d = strings.Trim(d, "/")
		if d == "" {
			continue
		}
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		out = append(out, d)
	}
	return out
}

// Delete sends one request for all dirs, retrying the whole request on 5xx
// and network errors. 4xx and token read errors are not retried.
func (d *appCacheDeleter) Delete(ctx context.Context, user string, dirs []string) error {
	dirs = normalizeCacheDirs(dirs)
	if len(dirs) == 0 {
		return nil
	}
	body, err := json.Marshal(appCacheDeleteRequest{User: user, Dirs: dirs})
	if err != nil {
		return err
	}

	var lastErr *appCacheDeleteError
	for attempt := 0; ; attempt++ {
		var retry bool
		lastErr, retry = d.once(ctx, body)
		if lastErr == nil {
			return nil
		}
		if !retry || attempt >= len(d.Backoff) {
			return lastErr
		}
		klog.Warningf("delete app cache user=%s dirs=%v attempt %d failed: %v", user, dirs, attempt+1, lastErr)
		select {
		case <-ctx.Done():
			lastErr.Err = errors.Join(lastErr.Err, ctx.Err())
			return lastErr
		case <-time.After(d.Backoff[attempt]):
		}
	}
}

func (d *appCacheDeleter) once(ctx context.Context, body []byte) (*appCacheDeleteError, bool) {
	// Read the token fresh each call; kubelet rotates the projected file.
	token, err := os.ReadFile(d.TokenPath)
	if err != nil {
		return &appCacheDeleteError{Err: fmt.Errorf("read noderoute token: %w", err)}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return &appCacheDeleteError{Err: err}, false
	}
	req.Header.Set("Content-Type", "application/json")
	credential := strings.TrimSpace(string(token))
	if credential == "" {
		return &appCacheDeleteError{Err: errors.New("empty noderoute token")}, false
	}
	req.Header.Set("l5d-require-id", "files-server.os-framework.serviceaccount.identity.os-mesh.cluster.local")
	req.Header.Set(constants.NoderouteTokenHeader, credential)

	resp, err := d.Client.Do(req)
	if err != nil {
		return &appCacheDeleteError{Err: err}, ctx.Err() == nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode == http.StatusOK {
		return nil, false
	}
	e := &appCacheDeleteError{Status: resp.StatusCode}
	// Only structured node outcomes belong in Kubernetes Warning events.
	var parsed appCacheDeleteResponse
	if json.Unmarshal(raw, &parsed) == nil && len(parsed.Nodes) > 0 {
		for _, n := range parsed.Nodes {
			if n.Status != "deleted" {
				e.Nodes = append(e.Nodes, n)
			}
		}
	}
	return e, resp.StatusCode >= 500
}
