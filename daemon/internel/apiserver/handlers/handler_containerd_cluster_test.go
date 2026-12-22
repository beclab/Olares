package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/daemon/pkg/cluster/fanout"
	"github.com/beclab/Olares/daemon/pkg/cluster/inventory"
	"github.com/gofiber/fiber/v2"
)

func TestMirrorFanoutFitsExistingProxyDeadline(t *testing.T) {
	for _, action := range []string{"mirror-status", "reconcile"} {
		t.Run(action, func(t *testing.T) {
			read := false
			withNodeDirectory(t, func(ctx context.Context) ([]inventory.Node, error) {
				read = true
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 30*time.Second || ctx.Err() != nil {
					t.Error("mirror fanout must share a bounded deadline starting at node discovery")
				}
				return nil, errors.New("offline inventory")
			})
			app := fiber.New()
			app.Get("/", func(c *fiber.Ctx) error {
				_, err := collectRegistry(c, nodeRegistryRequest{Action: action})
				return err
			})
			res, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if !read || res.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("read = %t, status = %d", read, res.StatusCode)
			}
		})
	}
}

// Registry node calls use the same master-side HTTP transport as other cluster
// operations. This peer accepts the connection but never produces a response.
type stalledRegistryPeerTransport struct{}

func (stalledRegistryPeerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() == "192.0.2.2" {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	const body = `{"code":200,"data":{"items":[]}}`
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func TestRegistryFanoutRetainsHealthyResultsWhenAPeerStalls(t *testing.T) {
	prev := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: stalledRegistryPeerTransport{}}
	t.Cleanup(func() { http.DefaultClient = prev })
	withNodeDirectory(t, func(context.Context) ([]inventory.Node, error) {
		return []inventory.Node{
			{NodeName: "a", IP: "192.0.2.1", Ready: true},
			{NodeName: "b", IP: "192.0.2.2", Ready: true},
			{NodeName: "c", IP: "192.0.2.3", Ready: true},
		}, nil
	})
	app := fiber.New()
	app.Get("/", func(c *fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.UserContext(), 150*time.Millisecond)
		defer cancel()
		c.SetUserContext(ctx)
		results, err := collectRegistry(c, nodeRegistryRequest{Action: "list"})
		if err != nil {
			return err
		}
		return c.JSON(results)
	})
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var results []fanout.NodeResult
	if err := json.NewDecoder(res.Body).Decode(&results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 || results[0].Status != fanout.StatusOK || results[1].Status != fanout.StatusTimeout || results[2].Status != fanout.StatusOK {
		t.Fatalf("unexpected per-node results: %+v", results)
	}
}
