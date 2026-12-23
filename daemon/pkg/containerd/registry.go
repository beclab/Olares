package containerd

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/pelletier/go-toml"
)

const (
	// CertsDDir is containerd's registry config_path (config v3). Each subdir is a
	// registry namespace (e.g. docker.io) holding a hosts.toml with its mirror
	// hosts. This replaces the deprecated inline registry.mirrors in config.toml,
	// which containerd 2.x ignores once config_path is set.
	CertsDDir = "/etc/containerd/certs.d"

	ParamRegistryName   = "registry"
	DefaultRegistryName = "docker.io"
)

func registryDir(registry string) string { return filepath.Join(certsDDir, registry) }

func registryHostsPath(registry string) string {
	return filepath.Join(registryDir(registry), "hosts.toml")
}

// canonicalServer is the upstream server URL for a registry namespace; it is the
// hosts.toml `server` fallback tried after the mirror hosts. docker.io is special:
// its registry API is served by registry-1.docker.io (docker.io itself does not
// serve /v2). containerd only auto-maps this when `server` is empty, so we spell
// it out because we always write `server`.
func canonicalServer(registry string) string {
	if registry == DefaultRegistryName {
		return "https://registry-1.docker.io"
	}
	return "https://" + registry
}

// readRegistryMirror returns the ordered mirror host endpoints for a registry
// from certs.d/<registry>/hosts.toml. A missing file yields nil (no error).
func readRegistryMirror(registry string) ([]string, error) {
	data, err := os.ReadFile(registryHostsPath(registry))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseHostsTOMLMirrors(data)
}

// parseHostsTOMLMirrors returns the [host."<url>"] mirror endpoints from a
// containerd certs.d hosts.toml, ordered by their position in the file (highest
// priority first). TOML tables are unordered as a data model, so — like
// containerd's own resolver — we recover precedence from each host table's source
// line number rather than map iteration order.
func parseHostsTOMLMirrors(data []byte) ([]string, error) {
	tree, err := toml.LoadBytes(data)
	if err != nil {
		return nil, err
	}
	hostTree, ok := tree.Get("host").(*toml.Tree)
	if !ok {
		return nil, nil
	}
	hosts := hostTree.Keys()
	// Note: use GetPath (single path element), not Get — Get treats the key as a
	// dot-separated path, which would mangle host URLs that contain dots/colons.
	sort.SliceStable(hosts, func(i, j int) bool {
		ti, _ := hostTree.GetPath([]string{hosts[i]}).(*toml.Tree)
		tj, _ := hostTree.GetPath([]string{hosts[j]}).(*toml.Tree)
		if ti == nil || tj == nil {
			return false
		}
		return ti.Position().Line < tj.Position().Line
	})
	return hosts, nil
}

// writeRegistryMirror writes certs.d/<registry>/hosts.toml with the given ordered
// endpoints as [host] entries (highest priority first), preserving upstream
// auth/TLS settings and settings on retained hosts. Empty endpoints removes a
// mirror-only file, but preserves a separately configured upstream. hosts.toml
// is consulted per-pull, so no containerd restart is needed.
func writeRegistryMirror(registry string, endpoints []string) error {
	registry, err := normalizeRegistryName(registry)
	if err != nil {
		return err
	}
	registryConfigMu.Lock()
	defer registryConfigMu.Unlock()
	return writeRegistryMirrorLocked(registry, endpoints)
}

func writeRegistryMirrorLocked(registry string, endpoints []string) error {
	if err := ensureRegistryNotZotManaged(registry); err != nil {
		return err
	}
	tree, err := readRegistryTree(registry)
	if err != nil {
		return err
	}
	if len(endpoints) == 0 && len(tree.Keys()) <= 2 && !tree.Has("header") && !tree.Has("skip_verify") {
		if err := os.Remove(registryHostsPath(registry)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if !tree.Has("server") {
		tree.Set("server", canonicalServer(registry))
	}
	return saveRegistryTree(registry, tree, endpoints)
}

func normalizeEndpoint(endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", fmt.Errorf("endpoint is required")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("mirror endpoint must be an HTTP or HTTPS URL without user information, query or fragment")
	}
	return u.String(), nil
}

// Imported configuration can contain credentials in URL components. Keep
// those files intact while returning only the endpoint address to clients.
func publicRegistryURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
}

// ListRegistries combines the cluster configuration with images discovered
// by the local runtime. A stale node file cannot reintroduce a deleted source.
func ListRegistries(ctx *fiber.Ctx, configs map[string]*RegistryConfig) ([]*Registry, error) {
	nameToRegistries := make(map[string]*Registry, len(configs))
	mirrorEndpointHosts := make(map[string]struct{})
	for name, cfg := range configs {
		nameToRegistries[name] = &Registry{Name: name, Endpoints: cfg.Endpoints}
		for _, ep := range cfg.Endpoints {
			if u, err := url.Parse(ep); err == nil {
				mirrorEndpointHosts[u.Hostname()] = struct{}{}
				mirrorEndpointHosts[u.Host] = struct{}{}
			}
		}
	}
	images, err := ListImages(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, image := range images {
		for _, host := range imageRegistries(image) {
			if _, isMirrorEndpoint := mirrorEndpointHosts[host]; isMirrorEndpoint {
				if _, configured := nameToRegistries[host]; !configured {
					continue
				}
			}
			if registry, ok := nameToRegistries[host]; !ok || registry == nil {
				nameToRegistries[host] = &Registry{Name: host}
			}
			nameToRegistries[host].ImageCount += 1
			nameToRegistries[host].ImageSize += image.Size
		}
	}
	var registries []*Registry
	for _, registry := range nameToRegistries {
		registries = append(registries, registry)
	}
	return registries, nil
}
