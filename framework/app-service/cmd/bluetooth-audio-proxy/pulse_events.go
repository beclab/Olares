package main

import (
	"context"
	"log"
	"os/exec"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/audiobroker"
)

const (
	pulseSubscribeInitialBackoff = 100 * time.Millisecond
	pulseSubscribeMaximumBackoff = 5 * time.Second
)

// pulseEvents wakes waiters whenever PulseAudio reports a source change. A
// waiter takes next() before checking state, so an event that lands between
// the check and the wait still wakes it.
type pulseEvents struct {
	mu      sync.Mutex
	changed chan struct{}
}

func newPulseEvents() *pulseEvents {
	return &pulseEvents{changed: make(chan struct{})}
}

// next returns a channel closed by the next source event. A nil receiver
// returns a nil channel, leaving callers on their fallback timer.
func (e *pulseEvents) next() <-chan struct{} {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.changed
}

func (e *pulseEvents) broadcast() {
	e.mu.Lock()
	defer e.mu.Unlock()
	close(e.changed)
	e.changed = make(chan struct{})
}

// run keeps one `pactl subscribe` alive for the whole proxy. Every
// (re)subscription broadcasts, since events may have been missed meanwhile.
func (e *pulseEvents) run(ctx context.Context, server string) {
	delay := pulseSubscribeInitialBackoff
	for ctx.Err() == nil {
		command := exec.CommandContext(ctx, "pactl", "-s", server, "subscribe")
		command.WaitDelay = time.Second
		started := time.Now()
		err := audiobroker.FollowPulseEvents(command, e.broadcast, func(event audiobroker.PulseEvent) {
			if event.Facility == "source" {
				e.broadcast()
			}
		})
		if ctx.Err() != nil {
			return
		}
		e.broadcast()
		if time.Since(started) > pulseSubscribeMaximumBackoff {
			delay = pulseSubscribeInitialBackoff
		}
		log.Printf("PulseAudio event subscription interrupted: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, pulseSubscribeMaximumBackoff)
	}
}
