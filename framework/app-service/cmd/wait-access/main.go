// Command wait-access checks the read-only startup dependency from the caller's
// own network namespace, after the native Linkerd sidecar has started.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const maxResponse = 8 << 20

type dependency struct {
	method, url, peer string
}

func target(name, namespace string) (dependency, error) {
	const suffix = ".serviceaccount.identity.os-mesh.cluster.local"
	switch {
	case name == "desktop" && regexp.MustCompile(`^user-space-[a-z0-9]([-a-z0-9]{0,49}[a-z0-9])?$`).MatchString(namespace):
		return dependency{http.MethodPost, "http://bfl." + namespace + ".svc.cluster.local/bfl/backend/v1/myapps", "bytetrade-controller." + namespace + suffix}, nil
	case name == "market" && namespace == "os-framework":
		return dependency{http.MethodGet, "http://app-service.os-framework.svc.cluster.local:6755/app-service/v1/apps/oamvalues", "app-service-runtime.os-framework" + suffix}, nil
	}
	return dependency{}, errors.New("invalid startup dependency or namespace")
}

func (d dependency) check(ctx context.Context, client *http.Client) error {
	var body io.Reader
	if d.method == http.MethodPost {
		body = strings.NewReader("{}")
	}
	req, err := http.NewRequestWithContext(ctx, d.method, d.url, body)
	if err != nil {
		return err
	}
	req.Header.Set("l5d-require-id", d.peer)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("dependency unreachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		return errors.New("incomplete or oversized response")
	}
	if d.method == http.MethodPost {
		// BFL wraps downstream authorization errors in an HTTP 200 response.
		var apps struct {
			Code *int
			Data struct{ Items json.RawMessage }
		}
		if json.Unmarshal(data, &apps) != nil || apps.Code == nil || *apps.Code != 0 ||
			len(apps.Data.Items) == 0 || apps.Data.Items[0] != '[' {
			return errors.New("BFL application list unavailable")
		}
	} else {
		var values struct {
			BFL struct{ Username string }
			GPU struct{ Type string }
		}
		if json.Unmarshal(data, &values) != nil || values.BFL.Username == "" || values.GPU.Type == "" {
			return errors.New("application chart values unavailable")
		}
	}
	return nil
}

func (d dependency) wait(ctx context.Context, client *http.Client, delay time.Duration) error {
	for {
		err := d.check(ctx, client)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w (last check: %v)", ctx.Err(), err)
		case <-time.After(delay + rand.N(max(time.Nanosecond, delay/4))):
			delay = min(4*time.Second, 2*delay)
		}
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: wait-access desktop|market")
	}
	d, err := target(args[0], os.Getenv("POD_NAMESPACE"))
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout:       3 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return d.wait(ctx, client, time.Second)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
