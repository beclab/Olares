package rules

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

// A snapshot is immutable after validation. Workers pin the revision while
// reconciling objects that must agree across network and mesh API groups.
var live atomic.Pointer[catalog]
var revisionLock sync.RWMutex

func current() *catalog {
	if c := live.Load(); c != nil {
		return c
	}
	return initial()
}

func Pin() func() {
	revisionLock.RLock()
	return revisionLock.RUnlock
}

// Derived caches a compiler index for exactly one revision.
func Derived[T any](compile func() T) func() T {
	var mu sync.Mutex
	var revision *catalog
	var result T
	return func() T {
		mu.Lock()
		defer mu.Unlock()
		c := current()
		if revision != c {
			result = compile()
			revision = c
		}
		return result
	}
}

type Revision struct{ data catalog }

func Parse(raw []byte) (*Revision, error) {
	var c catalog
	if err := yaml.UnmarshalStrict(raw, &c); err != nil {
		return nil, err
	}
	if c.ReceiverHTTP == nil {
		c.ReceiverHTTP = ReleaseReceivers()
	}
	if err := c.ReceiverHTTP.Validate(); err != nil {
		return nil, err
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	// These compilers resolve names outside the document, for cold-start
	// readiness, migration and tenant identity binding.
	for _, n := range []string{"systemserver-api", "infisical-vault", "tapr-http", "auth-backend-http", "app-service-api", "market-backend", "market-chart-repository", "files-backend-http", "vault-public-rpc"} {
		if c.Listeners[n].Port == 0 {
			return nil, fmt.Errorf("missing required listener %s", n)
		}
	}
	for _, key := range []string{"os-gateway.app-gateway", "os-framework.authelia-backend-strict", "tenant-space.olares-app", "tenant-space.wizard", "tenant-system.systemserver", "os-framework.vault-server", "os-protected.infisical"} {
		if !validSelector(c.TransportWorkloads[key].Selector) {
			return nil, fmt.Errorf("missing projection workload %s", key)
		}
	}
	if !slices.ContainsFunc(c.FrameworkHTTP["tenant-progress"], func(e Endpoint) bool { return e.Name == "market-app-progress" }) {
		return nil, fmt.Errorf("missing Market progress contract")
	}
	for _, n := range []string{"desktop", "legacy-proxy", "market", "gateway", "provider", "app-service", "vault"} {
		if c.FrameworkPrincipals[n] == "" {
			return nil, fmt.Errorf("missing required principal %s", n)
		}
	}
	for _, name := range []string{"tenant-auth-proxy", "tenant-systemserver", "tenant-bfl-list", "app-service-market", "app-service-settings", "catalog-probe", "gateway-callers", "gateway-jwks-ingress", "headscale", "infisical-events", "linkerd-discovery", "linkerd-identity", "market", "middleware-native", "tapr-http"} {
		if c.IngressManifests[name] == "" {
			return nil, fmt.Errorf("missing built-in ingress %s", name)
		}
	}
	for group, names := range map[string][]string{"special": {"app-service-chart-repository", "tapr-http", "infisical-user-events"}, "tenant": {"tenant-fsnotify-kvrocks", "authelia-bfl", "authelia-bfl-mesh", "vault-bfl"}} {
		for _, name := range names {
			found := false
			for _, row := range c.TransportFlows[group] {
				if row.Name == name {
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("missing built-in transport %s", name)
			}
		}
	}
	return &Revision{data: c}, nil
}

// Version identifies the immutable selection pinned by a worker. It is
// empty only for a legacy catalog without a service selection.
func Version() string { return current().version }
func (r *Revision) Bind(version string) *Revision {
	copy := *r
	copy.data.version = version
	return &copy
}

func (r *Revision) Activate() {
	revisionLock.Lock()
	defer revisionLock.Unlock()
	live.Store(&r.data)
}

func Seed() []byte { return append([]byte(nil), source...) }

func ValidPlatformCaller(ns, sa string, selector map[string]string) bool {
	return platformScope(ns) && len(validation.IsDNS1123Label(sa)) == 0 && sa != "default" && validSelector(selector) && selector["linkerd.io/control-plane-ns"] == ""
}
