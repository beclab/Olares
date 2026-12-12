// Package systemrules validates the activation catalog and builds immutable capability bindings.
package systemrules

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/util/validation"
)

var Release = rules.Activation

type Endpoint struct {
	Namespace  string
	Deployment string
	Account    string
	Selector   map[string]string
}

type Route struct {
	Name, Service, PortName           string
	Receiver, Parent, MeshName, Grant string
	Port                              int64
	Paths, Methods, Sources           []string
}

type Catalog struct {
	Revision  int64
	Receiver  Endpoint
	Receivers map[string]Endpoint
	Sources   map[string]Endpoint
	Routes    []Route
	Digest    string `json:"-"`
}

var literalPath = regexp.MustCompile(`^/([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+/?$`)

func Decode(raw string) (*Catalog, error) {
	var c Catalog
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return nil, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing release catalog data")
	}
	validName := func(s string) bool { return len(validation.IsDNS1123Label(s)) == 0 }
	if c.Revision < 1 || (len(c.Receivers) == 0 && (!validName(c.Receiver.Deployment) || !validName(c.Receiver.Account) || c.Receiver.Account == "default")) || len(c.Routes) == 0 || len(c.Routes) > 32 {
		return nil, fmt.Errorf("invalid release catalog or receiver")
	}
	for key, dst := range c.Receivers {
		if !validName(key) || !validName(dst.Deployment) || !validName(dst.Account) || dst.Account == "default" || len(dst.Selector) == 0 || c.Receiver.Deployment != "" {
			return nil, fmt.Errorf("invalid native receiver %q", key)
		}
	}
	for id, s := range c.Sources {
		if !validName(id) || !validName(s.Account) || s.Account == "default" || (s.Namespace != "tenant" && s.Namespace != "os-gateway") || (s.Deployment == "") == (len(s.Selector) == 0) || (s.Deployment != "" && !validName(s.Deployment)) {
			return nil, fmt.Errorf("invalid release source %s", id)
		}
	}
	names := map[string]bool{}
	matches := map[string]bool{}
	routeNames, grantNames := map[string]bool{}, map[string]bool{}
	for _, r := range c.Routes {
		if !validName(r.Name) || names[r.Name] || !validName(r.Service) || !validName(r.PortName) || r.Port < 1 || r.Port > 65535 || len(r.Sources) == 0 || len(r.Paths)*len(r.Methods) == 0 || len(r.Paths)*len(r.Methods) > 64 {
			return nil, fmt.Errorf("invalid release route %q", r.Name)
		}
		if len(c.Receivers) > 0 {
			if _, ok := c.Receivers[r.Receiver]; !ok || !validName(r.MeshName) || !validName(r.Parent) || !validName(r.Grant) || routeNames[r.MeshName] || grantNames[r.Grant] {
				return nil, fmt.Errorf("invalid native route %s", r.Name)
			}
			routeNames[r.MeshName], grantNames[r.Grant] = true, true
		}
		names[r.Name] = true
		for i, s := range r.Sources {
			if _, ok := c.Sources[s]; !ok || slices.Contains(r.Sources[:i], s) {
				return nil, fmt.Errorf("invalid source for %s", r.Name)
			}
		}
		for _, p := range r.Paths {
			for _, m := range r.Methods {
				key := fmt.Sprintf("%d %s %s", r.Port, m, p)
				if !literalPath.MatchString(p) || !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, m) || matches[key] {
					return nil, fmt.Errorf("invalid or duplicate match %s", key)
				}
				matches[key] = true
			}
		}
	}
	// An enrolled cluster may still store the former native Gateway contract.
	// Exclude it from both immutable capabilities and projected grants. Legacy
	// tenant-proxy catalogs have no named receiver and remain valid.
	active := slices.DeleteFunc(c.Routes, func(r Route) bool {
		return r.Receiver == "auth" && r.Name == "activation-login" && r.MeshName == "authelia-entry-verify"
	})
	if len(active) != len(c.Routes) {
		c.Routes = active
		effective, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		raw = string(effective)
	}
	c.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(raw)))
	return &c, nil
}

// Rules is the immutable HTTP capability published in AppCapabilitySet.
func (r Route) Rules() []any {
	var rules []any
	for _, p := range r.Paths {
		for _, m := range r.Methods {
			rules = append(rules, map[string]any{"method": m, "path": p, "pathType": "Exact"})
		}
	}
	return rules
}

func (s Endpoint) SourceNamespace(tenantNamespace string) string {
	if s.Namespace == "tenant" {
		return tenantNamespace
	}
	return s.Namespace
}

// MeshRoute carries only the active principals for a single route. An empty set
// keeps the exact match on its deny listener without publishing an allow.
func (r Route) MeshRoute(accounts []map[string]string) map[string]any {
	return map[string]any{"name": r.Name, "port": r.Port, "paths": r.Paths, "methods": r.Methods, "type": "Exact", "accounts": accounts}
}

// Matches is the Linkerd HTTPRoute representation of this reviewed capability.
func (r Route) Matches() []any {
	var out []any
	for _, path := range r.Paths {
		for _, method := range r.Methods {
			out = append(out, map[string]any{"method": method, "path": map[string]any{"type": "Exact", "value": path}})
		}
	}
	return out
}
