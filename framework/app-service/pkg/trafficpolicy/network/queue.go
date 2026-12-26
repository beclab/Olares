package network

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/telemetry"
	core "k8s.io/api/core/v1"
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
	control         *meta.PartialObjectMetadata
	mu              sync.Mutex
	pending         changeSet
}

func (q *namespaceQueue) invalidate() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = changeSet{all: true}
	q.control = nil
}

// An application can join or gain mesh protection without changing any
// other fence. Loss, replacement or incomplete scope requires a full audit.
func (s *changeSet) addedScopes(old, next *meta.PartialObjectMetadata) bool {
	if old.Annotations[access.NamespacesKey] == next.Annotations[access.NamespacesKey] {
		return true
	}
	before, _, err := access.Scope(&core.Namespace{ObjectMeta: old.ObjectMeta}, old.UID)
	if err != nil || len(before) == 0 {
		return false
	}
	after, _, err := access.Scope(&core.Namespace{ObjectMeta: next.ObjectMeta}, next.UID)
	if err != nil {
		return false
	}
	for name, f := range before {
		if after[name].UID != f.UID || f.Mesh && !after[name].Mesh {
			return false
		}
	}
	for name, f := range after {
		if before[name].UID == "" || f.Mesh != before[name].Mesh {
			if !access.ApplicationNamespace(name) || isInfrastructure(name) {
				return false
			}
			s.enqueue(name)
		}
	}
	return true
}

// Only use watch metadata to narrow invalidations. The writer always
// authenticates the current scope and listeners from a live snapshot.
func (s *changeSet) entryDelta(old, next *meta.PartialObjectMetadata) bool {
	if old == nil || old.UID == "" || old.UID != next.UID || old.DeletionTimestamp != nil || next.DeletionTimestamp != nil || !maps.Equal(old.Labels, next.Labels) {
		return false
	}
	const routes = access.Group + "/entry-routes"
	other := func(o *meta.PartialObjectMetadata) map[string]string {
		m := maps.Clone(o.Annotations)
		delete(m, EntrancesKey)
		delete(m, routes)
		delete(m, access.NamespacesKey)
		return m
	}
	if !maps.Equal(other(old), other(next)) || !s.addedScopes(old, next) {
		return false
	}
	if old.Annotations[EntrancesKey] != next.Annotations[EntrancesKey] {
		var a, b map[string]Entrance
		if json.Unmarshal([]byte(old.Annotations[EntrancesKey]), &a) != nil || json.Unmarshal([]byte(next.Annotations[EntrancesKey]), &b) != nil || a == nil || b == nil {
			return false
		}
		for id, l := range a {
			if !reflect.DeepEqual(l, b[id]) {
				s.enqueue(l.Namespace)
				s.enqueue(b[id].Namespace)
			}
		}
		for id, l := range b {
			if _, ok := a[id]; !ok {
				s.enqueue(l.Namespace)
			}
		}
	}
	// Route UIDs fence the mesh writer. NetworkPolicy inputs depend on
	// listeners and the separately watched SRRs, not the UID registry.
	return true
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
			prev := q.control
			q.control = o
			if !s.all && !s.entryDelta(prev, o) {
				s.all = true
			}
			break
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
			start := time.Now()
			result, err := e.sync(attempt, batch)
			telemetry.Observe("network", start, err != nil || !result.retry.empty() || !result.pending.empty())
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
