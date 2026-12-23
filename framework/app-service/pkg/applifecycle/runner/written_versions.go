package runner

import (
	"strconv"
	"sync"
	"time"
)

// unconfirmedWriteTTL bounds how long a ResourceVersion is treated as
// written past when the write returned an error other than Conflict
// or NotFound. Such a write may or may not have landed; if it did
// not, the object stays at that version and every read of it would
// otherwise be skipped forever.
const unconfirmedWriteTTL = 30 * time.Second

// staleReadRequeue is how soon a Reconcile that read an outdated AM
// tries again. The informer event for the newer version usually
// triggers it first.
const staleReadRequeue = 200 * time.Millisecond

// writtenVersions is the Runner's expectations for the informer cache,
// in the spirit of the ReplicaSet controller's: after writing an AM
// the Runner expects to see a newer version than the one it wrote
// over, and a Reconcile that still reads that one decides nothing.
//
// A write succeeds only against the object's latest version, and the
// cache never goes backwards. A live read can also record a version
// the cache has not served. A cached version older than one still
// recorded is behind the server and does not clear the set. Any other
// version this process has not written over means the cache has caught
// up, and the set is cleared.
//
// A Reconcile on an outdated read would judge the AM by a state it
// already left: Tick re-dispatches the left phase's workload when no
// claim is held, and a queued user operation is dropped when that
// state does not accept it.
type writtenVersions struct {
	mu sync.Mutex
	// byAM maps an AM name to the versions written over. The value is
	// when the entry stops counting; zero means until the cache moves
	// past it.
	byAM map[string]map[string]time.Time
}

// wroteOver records that a write replaced resourceVersion. A zero
// expires keeps the entry until the cache serves a newer version.
// A version already recorded is only extended: a later unconfirmed
// write must not turn a confirmed write's permanent entry into a
// 30s one, and a confirmed write replaces a 30s entry.
func (v *writtenVersions) wroteOver(name, resourceVersion string, expires time.Time) {
	if resourceVersion == "" {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.byAM == nil {
		v.byAM = make(map[string]map[string]time.Time)
	}
	set := v.byAM[name]
	if set == nil {
		set = make(map[string]time.Time)
		v.byAM[name] = set
	}
	if cur, ok := set[resourceVersion]; ok {
		if cur.IsZero() || (!expires.IsZero() && !expires.After(cur)) {
			return
		}
	}
	set[resourceVersion] = expires
}

// outdated reports whether resourceVersion is one this process has
// already written over. A missing version normally means the cache
// has caught up, and the set is cleared. A greater resourceVersion
// still recorded means this cached version is behind the server, so
// the set stays.
//
// An expired unconfirmed entry is dropped, unless a greater
// resourceVersion is still recorded. Recording that version means a
// patch was sent against it, so this one is behind the server whether
// or not that patch landed. The entry stays so the next read of it
// does not clear the greater one. A smaller recorded version does
// not: the version being read may be the current one, and its own
// deadline has passed.
func (v *writtenVersions) outdated(name, resourceVersion string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	set := v.byAM[name]
	expires, ok := set[resourceVersion]
	if !ok {
		if newerRecordedVersion(set, resourceVersion) {
			return true
		}
		delete(v.byAM, name)
		return false
	}
	if !expires.IsZero() && !now.Before(expires) {
		if newerRecordedVersion(set, resourceVersion) {
			return true
		}
		delete(set, resourceVersion)
		return false
	}
	return true
}

// newerRecordedVersion reports a greater resourceVersion still in the
// set. Versions are the API server's decimal etcd revisions. A value
// that is not decimal is not proof: treating it as newer would keep a
// current version outdated after its deadline.
func newerRecordedVersion(set map[string]time.Time, version string) bool {
	read, err := strconv.ParseUint(version, 10, 64)
	if err != nil {
		return false
	}
	for rv := range set {
		other, err := strconv.ParseUint(rv, 10, 64)
		if err != nil || other <= read {
			continue
		}
		return true
	}
	return false
}

func (v *writtenVersions) forget(name string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.byAM, name)
}
