package inputbroker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeviceIDMatchesGenericPathPlugin(t *testing.T) {
	const want = "5fe14e9a01f3f942eaadcbf6db97ab683b3a404b"
	if got := deviceID("/run/olares-input-broker/devices/slot-0"); got != want {
		t.Fatalf("device ID=%s, want %s", got, want)
	}
}

func TestFileResolverExpiresAndFiltersRoutes(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "routes.json")
	data := `{"schemaVersion":1,"validUntil":"2026-12-03T12:00:10Z","routes":[{"slotDeviceID":"slot-0","physicalRef":"pad-a","physicalPath":"/dev/input/event11"},{"slotDeviceID":"slot-1","physicalRef":"pad-b","physicalPath":"/tmp/not-input"},{"slotDeviceID":"unknown","physicalRef":"pad-c","physicalPath":"/dev/input/event12"}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	slots := []*Slot{{Index: 0, DeviceID: "slot-0"}, {Index: 1, DeviceID: "slot-1"}}
	resolver := FileResolver{Path: path, Now: func() time.Time { return now }}
	routes, err := resolver.Resolve(context.Background(), slots)
	if err != nil || len(routes) != 1 || routes[0].Slot != slots[0] || routes[0].PhysicalRef != "pad-a" {
		t.Fatalf("routes=%#v err=%v", routes, err)
	}
	resolver.Now = func() time.Time { return now.Add(11 * time.Second) }
	routes, err = resolver.Resolve(context.Background(), slots)
	if err != nil || len(routes) != 0 {
		t.Fatalf("expired routes=%#v err=%v", routes, err)
	}
}

type errorResolver struct{ err error }

func (r errorResolver) Resolve(context.Context, []*Slot) ([]Route, error) { return nil, r.err }

func TestResolverErrorRevokesActiveRoute(t *testing.T) {
	done := make(chan error, 1)
	canceled := make(chan struct{})
	b := &Broker{
		Pool: &Pool{Slots: []*Slot{{Index: 0}}}, Resolver: errorResolver{err: os.ErrPermission},
		active: map[int]activeRoute{0: {key: "old", cancel: func() { close(canceled); done <- nil }, done: done}},
	}
	if err := b.reconcile(context.Background()); err == nil {
		t.Fatal("resolver error was not returned")
	}
	select {
	case <-canceled:
	default:
		t.Fatal("active route was not revoked")
	}
	if len(b.active) != 0 {
		t.Fatalf("active routes=%#v", b.active)
	}
}
