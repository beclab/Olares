package network

import (
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
)

const (
	syncTimeout    = 90 * time.Second
	resyncInterval = 2 * time.Minute
)

var platformNamespaces = slices.Concat(security.OSSystemNamespaces, security.OSNetworkNamespaces,
	security.OSProtectedNamespaces, security.OSMeshNamespaces, security.OSGatewayNamespaces)

// Tenant failures still trigger isolation and retries. Only the system
// baseline gates installation of the platform and framework charts.
type syncResult struct {
	baseline       bool
	awaitingHelm   bool
	retry, pending changeSet
}

// A namespace UID is recorded only on a subsequent read that matched every
// desired policy and found no stale policies left to remove.
func baselineReady(spaces []core.Namespace, status map[string]string) bool {
	for _, name := range platformNamespaces {
		if value := status["ns."+name]; value == "" || value == "blocked" || value == "pending" {
			return false
		}
	}
	for i := range spaces {
		ns := &spaces[i]
		if isInfrastructure(ns.Name) && (!active(ns) || status["ns."+ns.Name] != string(ns.UID)) {
			return false
		}
	}
	return true
}

type readiness struct {
	lastSuccess atomic.Pointer[time.Time]
}

func (r *readiness) set(ready bool) {
	if !ready {
		r.lastSuccess.Store(nil)
		return
	}
	now := time.Now()
	r.lastSuccess.Store(&now)
}

// Never keep advertising a previous success if the reconciliation loop stalls.
func (r *readiness) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet || req.URL.Path != "/readyz" {
		http.NotFound(w, req)
		return
	}
	last := r.lastSuccess.Load()
	if last == nil || time.Since(*last) > resyncInterval+syncTimeout {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}
