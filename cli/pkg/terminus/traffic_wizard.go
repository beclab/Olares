package terminus

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"
)

func (r *Rollout) WaitWizard(ctx context.Context, localIP string) error {
	if r.activated {
		return nil
	}
	var last error
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer c.CloseIdleConnections()
	err := wait.PollUntilContextCancel(ctx, 3*time.Second, true, func(ctx context.Context) (bool, error) {
		last = probeWizard(ctx, c, "http://"+localIP+":30180")
		return last == nil, nil
	})
	if err != nil {
		return fmt.Errorf("Wizard entry not ready (%v): %w", last, err)
	}
	return nil
}

// Exercise the actual entry without depending on the frontend build layout.
func probeWizard(ctx context.Context, c *http.Client, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/", nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Wizard: HTTP %d", res.StatusCode)
	}
	if !strings.EqualFold(strings.TrimSpace(strings.SplitN(res.Header.Get("Content-Type"), ";", 2)[0]), "text/html") {
		return fmt.Errorf("unexpected Wizard response")
	}
	var first [1]byte
	_, err = io.ReadFull(res.Body, first[:])
	return err
}
