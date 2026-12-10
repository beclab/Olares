package audiobroker

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/bindings"
)

const DefaultBindingStaleAfter = 90 * time.Second

// BindingView is the broker's copy of the bindings the device access agent
// currently authorizes. A view that has not been refreshed within StaleAfter
// authorizes nothing, so losing the agent revokes every stream.
type BindingView struct {
	StaleAfter time.Duration
	Now        func() time.Time

	mu        sync.Mutex
	node      string
	keys      map[string]struct{}
	updatedAt time.Time
	changed   chan struct{}
}

func NewBindingView() *BindingView {
	return &BindingView{StaleAfter: DefaultBindingStaleAfter, changed: make(chan struct{})}
}

// Replace installs a complete snapshot from the agent of node.
func (v *BindingView) Replace(node string, keys []string) {
	set := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		set[key] = struct{}{}
	}
	v.mu.Lock()
	v.node = node
	v.keys = set
	v.updatedAt = v.now()
	close(v.changed)
	v.changed = make(chan struct{})
	v.mu.Unlock()
}

// Follow keeps the view in sync with the agent until ctx is canceled.
func (v *BindingView) Follow(ctx context.Context, socket string) {
	for ctx.Err() == nil {
		err := bindings.Watch(ctx, socket, func(snapshot bindings.Snapshot) {
			v.Replace(snapshot.Node, snapshot.Bindings)
		})
		if err != nil && ctx.Err() == nil {
			log.Printf("audio bindings watch interrupted: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// state reports whether key is active, when that answer expires if no new
// snapshot arrives, and a channel closed by the next snapshot.
func (v *BindingView) state(key string) (bool, time.Duration, <-chan struct{}) {
	v.mu.Lock()
	defer v.mu.Unlock()
	remaining := v.updatedAt.Add(v.StaleAfter).Sub(v.now())
	if v.updatedAt.IsZero() || remaining <= 0 {
		return false, 0, v.changed
	}
	_, active := v.keys[key]
	return active, remaining, v.changed
}

// Node is the node name reported by the agent, or "" before the first
// snapshot.
func (v *BindingView) Node() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.node
}

// WaitActive tolerates the agent pushing the broker snapshot slightly after
// the Pod snapshot that carried the ticket.
func (v *BindingView) WaitActive(ctx context.Context, key string, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		active, _, changed := v.state(key)
		if active {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-changed:
		}
	}
}

// RevokeWhenInactive calls revoke once key leaves the view or the view goes
// stale, and returns when that happens or ctx is canceled.
func (v *BindingView) RevokeWhenInactive(ctx context.Context, key string, revoke func()) {
	for {
		active, remaining, changed := v.state(key)
		if !active {
			revoke()
			return
		}
		stale := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			stale.Stop()
			return
		case <-changed:
		case <-stale.C:
		}
		stale.Stop()
	}
}

func (v *BindingView) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}
