package network

import (
	"context"
	"sync"
	"time"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"
)

// One consumer owns the shared receipt. Coalesce the namespace keys while
// it is busy and swap the pending set before reading any API objects.
type changeSet struct {
	names                          sets.Set[string]
	all, dependencies, nodes, poll bool
}

func (s changeSet) includes(name string) bool { return s.all || s.names.Has(name) }
func (s changeSet) empty() bool {
	return !s.all && !s.dependencies && !s.nodes && !s.poll && len(s.names) == 0
}

func (s *changeSet) enqueue(name string) {
	if s.all || name == "" {
		return
	}
	if s.names == nil {
		s.names = sets.New[string]()
	}
	s.names.Insert(name)
}

type namespaceQueue struct {
	wizardNamespace string
	mu              sync.Mutex
	pending         changeSet
}

func (q *namespaceQueue) invalidate() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = changeSet{all: true}
}

func (q *namespaceQueue) add(resource string, o *meta.PartialObjectMetadata) {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := &q.pending
	switch resource {
	case "networkpolicies", "services":
		s.enqueue(o.Namespace)
	case "namespaces":
		if o.Name == ControlNamespace {
			s.all = true
			return
		}
		s.enqueue(o.Name)
		s.enqueue("os-gateway")
	case "users":
		s.enqueue(q.wizardNamespace)
	case "nodes":
		s.nodes = true
		s.enqueue(q.wizardNamespace)
	case "gateways":
		if o.Namespace == "os-gateway" && o.Name == "app-gateway" {
			s.enqueue(o.Namespace)
		}
	case "endpointslices":
		if q.wizardNamespace != "" && o.Namespace == q.wizardNamespace {
			s.enqueue(o.Namespace)
			break
		}
		// Label removal must invalidate the old JWKS binding as well.
		s.enqueue("os-framework")
	case "applications", "applicationmanagers", "sharedrouteregistries":
		s.dependencies = true
	default:
		s.all = true
	}
	// A burst of short-lived namespaces must not grow the queue without bound.
	if len(s.names) > 1024 {
		q.pending = changeSet{all: true}
	}
}

func (q *namespaceQueue) requeue(s changeSet) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for name := range s.names {
		q.pending.enqueue(name)
	}
}

func (q *namespaceQueue) take() changeSet {
	q.mu.Lock()
	defer q.mu.Unlock()
	next := q.pending
	q.pending = changeSet{}
	return next
}

func (e *executor) process(ctx context.Context, events *namespaceQueue, ready *readiness, serverErr <-chan error) error {
	// Fixed deadlines cannot be postponed by an active watch. A short
	// batching window also prevents our own writes from spinning the loop.
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var full, helm, retryAt time.Time
	var failed changeSet
	for ctx.Err() == nil {
		now := time.Now()
		batch := events.take()
		if !now.Before(full) {
			batch = changeSet{all: true}
			full = now.Add(resyncInterval)
		}
		if !helm.IsZero() && !now.Before(helm) {
			// The installer changes a single completion annotation. Perform
			// a full read only when that fence actually changes.
			batch.poll = true
		}
		if !now.Before(retryAt) {
			if failed.all {
				batch.all = true
			}
			for ns := range failed.names {
				batch.enqueue(ns)
			}
			failed = changeSet{}
			retryAt = time.Time{}
		}
		if !batch.empty() {
			attempt, end := context.WithTimeout(ctx, syncTimeout)
			result, err := e.sync(attempt, batch)
			ready.set(result.baseline && attempt.Err() == nil)
			end()
			if err != nil && ctx.Err() == nil {
				klog.ErrorS(err, "Network reconciliation incomplete")
			}
			if err != nil || !result.retry.empty() {
				if result.retry.empty() {
					failed = changeSet{all: true}
				} else {
					for ns := range result.retry.names {
						failed.enqueue(ns)
					}
				}
				if retryAt.IsZero() {
					retryAt = time.Now().Add(5 * time.Second)
				}
			}
			events.requeue(result.pending)
			if result.awaitingHelm {
				if !now.Before(helm) {
					helm = now.Add(3 * time.Second)
				}
			} else {
				helm = time.Time{}
			}
		}
		select {
		case err := <-serverErr:
			return err
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
	return nil
}
