package main

import (
	"context"
	"log"
	"sync"
	"time"
)

const (
	maxPendingDevices    = 256
	reportInitialBackoff = time.Second
	reportMaximumBackoff = 30 * time.Second
	reportRequestTimeout = 10 * time.Second
)

// eventQueue decouples the xdg-dbus-proxy log reader from the agent. Push
// never blocks: if the reader stalls, the proxy blocks writing its log and
// stops forwarding D-Bus traffic for the whole application.
//
// The agent keeps only the newest event of each device session and rejects
// older sequences as stale, so a newer event replaces a pending one for the
// same device without losing information.
type eventQueue struct {
	mu      sync.Mutex
	pending map[string]sessionEvent
	ready   chan struct{}
}

func newEventQueue() *eventQueue {
	return &eventQueue{pending: map[string]sessionEvent{}, ready: make(chan struct{}, 1)}
}

func eventKey(event sessionEvent) string {
	return event.Adapter + "/" + event.Address
}

// Push reports false when the event was dropped because too many devices
// already have pending events.
func (q *eventQueue) Push(event sessionEvent) bool {
	q.mu.Lock()
	key := eventKey(event)
	if _, exists := q.pending[key]; !exists && len(q.pending) >= maxPendingDevices {
		q.mu.Unlock()
		return false
	}
	q.pending[key] = event
	q.mu.Unlock()
	q.signal()
	return true
}

// requeue puts back an event that failed transiently unless a newer event for
// the same device arrived meanwhile.
func (q *eventQueue) requeue(event sessionEvent) {
	q.mu.Lock()
	key := eventKey(event)
	if current, exists := q.pending[key]; !exists || current.Sequence < event.Sequence {
		q.pending[key] = event
	}
	q.mu.Unlock()
	q.signal()
}

func (q *eventQueue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// Pop returns the oldest pending event, waiting until one is available.
func (q *eventQueue) Pop(ctx context.Context) (sessionEvent, bool) {
	for {
		q.mu.Lock()
		var oldest sessionEvent
		found := false
		for _, event := range q.pending {
			if !found || event.Sequence < oldest.Sequence {
				oldest, found = event, true
			}
		}
		if found {
			delete(q.pending, eventKey(oldest))
		}
		q.mu.Unlock()
		if found {
			return oldest, true
		}
		select {
		case <-q.ready:
		case <-ctx.Done():
			return sessionEvent{}, false
		}
	}
}

func (q *eventQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending)
}

type eventReporter struct {
	queue          *eventQueue
	report         func(context.Context, sessionEvent) error
	initialBackoff time.Duration
	maximumBackoff time.Duration
}

// Run delivers events until ctx is cancelled. Events the agent rejects as
// non-retryable are dropped; transport failures, such as a node without an
// agent, are retried with backoff while newer events keep replacing them.
func (r *eventReporter) Run(ctx context.Context) {
	backoff := r.initialBackoff
	for {
		event, ok := r.queue.Pop(ctx)
		if !ok {
			return
		}
		err := r.report(ctx, event)
		if err == nil {
			backoff = r.initialBackoff
			continue
		}
		if isPermanentReportError(err) {
			log.Printf("drop Bluetooth %s event sequence %d: %v", event.Operation, event.Sequence, err)
			backoff = r.initialBackoff
			continue
		}
		log.Printf("report Bluetooth %s event sequence %d, retrying in %s: %v", event.Operation, event.Sequence, backoff, err)
		r.queue.requeue(event)
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
		if backoff *= 2; backoff > r.maximumBackoff {
			backoff = r.maximumBackoff
		}
	}
}
