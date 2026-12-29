package projection

import (
	"context"
	"errors"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/types"
)

// Lease is scoped to one receiver process and one authorization. Renewals
// must arrive through the authenticated control channel, never HTTP headers.
type Lease struct {
	mu                  sync.Mutex
	pod                 types.UID
	container, revision string
	expires             time.Time
	sequence            uint64
	ctx                 context.Context
	close               context.CancelFunc
	timer               *time.Timer
}

type Receipt struct {
	Pod                 types.UID
	Container, Revision string
	Issued, Expires     time.Time
	Sequence            uint64
}

const maxLease = 30 * time.Second

func NewLease(pod types.UID, container, revision string) *Lease {
	return &Lease{pod: pod, container: container, revision: revision}
}

func (l *Lease) Renew(r Receipt) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.pod == "" || l.container == "" || l.revision == "" || r.Pod != l.pod || r.Container != l.container || r.Revision != l.revision ||
		r.Sequence <= l.sequence || r.Issued.After(now) || !r.Expires.After(now) || r.Expires.Sub(r.Issued) > maxLease {
		return errors.New("stale or unbound proxy receipt")
	}
	if l.ctx != nil && !now.Before(l.expires) {
		l.stop()
		return errors.New("expired lease")
	}
	if l.ctx == nil {
		l.ctx, l.close = context.WithCancel(context.Background())
	}
	if l.timer != nil {
		l.timer.Stop()
	}
	l.sequence, l.expires = r.Sequence, r.Expires
	l.timer = time.AfterFunc(time.Until(r.Expires), func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.sequence == r.Sequence {
			l.stop()
		}
	})
	return nil
}

// Stream returns a cancellation signal for a request or upgraded connection.
// A stopped lease is terminal: a new authorization creates a new Lease.
func (l *Lease) Stream() (context.Context, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx == nil || !time.Now().Before(l.expires) {
		return nil, false
	}
	return l.ctx, true
}

func (l *Lease) stop() {
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	if l.close != nil {
		l.close()
		l.close = nil
		l.ctx = nil
	}
	l.revision = ""
}

func (l *Lease) Revoke() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stop()
}
