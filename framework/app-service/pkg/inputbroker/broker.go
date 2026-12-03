package inputbroker

import (
	"context"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"
)

type Route struct {
	Slot         *Slot
	PhysicalRef  string
	PhysicalPath string
}

func (r Route) key() string {
	return fmt.Sprintf("%d\x00%s\x00%s", r.Slot.Index, r.PhysicalRef, r.PhysicalPath)
}

type Resolver interface {
	Resolve(context.Context, []*Slot) ([]Route, error)
}

type Broker struct {
	Pool     *Pool
	Resolver Resolver
	Logger   *log.Logger
	Interval time.Duration

	mu     sync.Mutex
	active map[int]activeRoute
}

type activeRoute struct {
	key    string
	cancel context.CancelFunc
	done   <-chan error
}

func (b *Broker) Run(ctx context.Context) error {
	if b.Pool == nil || len(b.Pool.Slots) == 0 {
		return nil
	}
	if b.Resolver == nil {
		return fmt.Errorf("input resolver is required")
	}
	if b.Logger == nil {
		b.Logger = log.Default()
	}
	if b.Interval <= 0 {
		b.Interval = 2 * time.Second
	}
	b.active = map[int]activeRoute{}
	ticker := time.NewTicker(b.Interval)
	defer ticker.Stop()
	defer b.stopAll()
	for {
		if err := b.reconcile(ctx); err != nil && ctx.Err() == nil {
			b.Logger.Printf("input route reconciliation failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (b *Broker) reconcile(ctx context.Context) error {
	routes, err := b.Resolver.Resolve(ctx, b.Pool.Slots)
	resolveErr := err
	if err != nil {
		routes = nil
	}
	desired := map[int]Route{}
	for _, route := range routes {
		if route.Slot != nil && route.PhysicalPath != "" {
			if _, exists := desired[route.Slot.Index]; !exists {
				desired[route.Slot.Index] = route
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for index, active := range b.active {
		finished := false
		select {
		case runErr := <-active.done:
			finished = true
			if runErr != nil && ctx.Err() == nil {
				b.Logger.Printf("input forwarding stopped slot=%d: %v", index, runErr)
			}
		default:
		}
		route, wanted := desired[index]
		if !finished && wanted && active.key == route.key() {
			delete(desired, index)
			continue
		}
		active.cancel()
		if !finished {
			select {
			case <-active.done:
			case <-time.After(time.Second):
			}
		}
		if index >= 0 && index < len(b.Pool.Slots) {
			resetSlot(b.Pool.Slots[index])
		}
		delete(b.active, index)
	}
	indices := make([]int, 0, len(desired))
	for index := range desired {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	for _, index := range indices {
		route := desired[index]
		routeCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- forwardEvents(routeCtx, route.Slot, route.PhysicalPath) }()
		b.active[index] = activeRoute{key: route.key(), cancel: cancel, done: done}
		b.Logger.Printf("started input forwarding slot=%d physical=%s", index, route.PhysicalRef)
	}
	return resolveErr
}

func (b *Broker) stopAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for index, active := range b.active {
		active.cancel()
		select {
		case <-active.done:
		case <-time.After(time.Second):
		}
		if index >= 0 && index < len(b.Pool.Slots) {
			resetSlot(b.Pool.Slots[index])
		}
		delete(b.active, index)
	}
}
