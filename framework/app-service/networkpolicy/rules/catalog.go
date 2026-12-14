// Package rules holds the active CR snapshot shared by the transport and mesh compilers.
package rules

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
)

type release struct {
	Profile, Target string
	Policies        []string
}

type Endpoint struct{ Name, Method, Path, PathType string }

type MarketOperation struct {
	Endpoint
	Query struct{ Name, Value string }
}

type Listener struct {
	Enrollment string
	Port       int32
	Selector   map[string]string
}
type HTTPCall struct {
	Name, Listener, Method, Path, PathType, Caller string
	Selector                                       map[string]string
	routeName                                      string
}

// RouteName is shared by independent callers of the same exact operation.
func (c HTTPCall) RouteName() string { return c.routeName }

type AuthRule struct {
	Name, Method, Path string
	Callers            []string
}

type transport struct {
	OpenNamespace             string
	ProxyPort                 int32
	UDPSelector, MeshSelector meta.LabelSelector
}
type Approval struct {
	Enabled                            bool
	Relation, Ownership, WorkloadClass string
	RequirePlatformReview              []string
}
type WizardRule struct{ Listener, Route, PathPrefix, Authentication string }
type TAPRLegacy struct {
	Identity   string
	Operations []Operation
}
type Caller struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}
type FilesGrant struct {
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	PathType string   `json:"pathType,omitempty"`
	Callers  []Caller `json:"callers"`
}
type FilesProfile struct {
	Enforce bool         `json:"enforce"`
	Grants  []FilesGrant `json:"grants,omitempty"`
}

func AuthProxyPrefix() string { return current().AuthProxyPrefix }

type catalog struct {
	AuthProxyPrefix                        string
	LegacyDesktopReads                     []string
	ReadExtensions                         map[string]string
	version                                string
	ReceiverHTTP                           ReceiverHTTP
	Files                                  FilesProfile
	NativeIngressPolicies                  []string
	LegacyProxyServices                    map[string][]string
	FrameworkPrincipals                    map[string]string
	LegacyMarketPrefix                     string
	TransportWorkloads                     map[string]Workload
	TransportServices                      map[string]Service
	TransportFlows                         map[string][]flow
	TransportAPIClients, TransportWebhooks []controlPeer
	Middleware                             []MiddlewareService
	WizardBootstrap                        WizardRule
	LegacyTAPR                             TAPRLegacy
	DefaultApproval                        Approval
	NamespaceTransport                     transport
	Listeners                              map[string]Listener
	ProtectedHTTP                          []HTTPCall
	FrameworkHTTP                          map[string][]Endpoint
	MarketOperations                       map[string][]MarketOperation
	IngressManifests, MeshManifests        map[string]string
	Activation                             string
	StaticIngress, ClusterUDP              []string
	ReleaseMesh                            []release
	AuthCallers                            map[string]map[string]string
	TenantAuth                             []AuthRule
}

func LegacyDesktopRead(name string) bool { return slices.Contains(current().LegacyDesktopReads, name) }

func (c catalog) validate() error {
	if err := c.validateTransport(); err != nil {
		return err
	}
	if c.Activation == "" || len(c.StaticIngress) == 0 || len(c.ReleaseMesh) == 0 || len(c.TenantAuth) == 0 {
		return fmt.Errorf("incomplete platform traffic rules")
	}
	if !literalPath.MatchString(c.AuthProxyPrefix) {
		return fmt.Errorf("invalid Auth proxy prefix")
	}
	for name, prefix := range c.ReadExtensions {
		_, framework := c.FrameworkHTTP[name]
		_, receiver := c.ReceiverHTTP[name]
		if framework == receiver || !literalPath.MatchString(prefix) || !strings.HasSuffix(prefix, "/") {
			return fmt.Errorf("invalid read scope %s", name)
		}
	}
	if !literalPath.MatchString(c.LegacyMarketPrefix) {
		return fmt.Errorf("invalid legacy Market scope")
	}
	for role, account := range c.FrameworkPrincipals {
		ns, sa, ok := strings.Cut(account, "/")
		if !ok || len(validation.IsDNS1123Label(role)) != 0 || !transportScope(ns) || len(validation.IsDNS1123Label(sa)) != 0 || sa == "default" {
			return fmt.Errorf("invalid framework principal %s", role)
		}
	}
	w := c.WizardBootstrap
	if w.Listener != "wizard-http" || w.Route != "wizard-browser" || w.PathPrefix != "/" || w.Authentication != "anonymous" || c.Listeners[w.Listener].Port != 80 {
		return fmt.Errorf("invalid first-install Wizard rule")
	}
	legacy := c.LegacyTAPR
	if legacy.Identity != "*.serviceaccount.identity.linkerd.cluster.local" || len(legacy.Operations) == 0 || len(legacy.Operations) > 64 {
		return fmt.Errorf("invalid legacy TAPR contract")
	}
	for i, op := range legacy.Operations {
		if !literalPath.MatchString(op.Path) || slices.Contains(legacy.Operations[:i], op) ||
			!(op.Method == "GET" && op.PathType == "PathPrefix" || op.Method == "POST" && op.PathType == "Exact") {
			return fmt.Errorf("invalid legacy TAPR operation")
		}
	}
	a := c.DefaultApproval
	if a.Relation != "SameUser" || a.Ownership != "User" || a.WorkloadClass != "Application" || !slices.Contains(a.RequirePlatformReview, "PlatformReview") {
		return fmt.Errorf("automatic approval cannot extend beyond a private same-user application")
	}
	nt := c.NamespaceTransport
	if nt.OpenNamespace != "os-gpu" || nt.ProxyPort != 4143 || nt.MeshSelector.MatchLabels["linkerd.io/control-plane-ns"] != "os-mesh" || len(nt.UDPSelector.MatchExpressions) == 0 || len(nt.MeshSelector.MatchExpressions) == 0 {
		return fmt.Errorf("invalid namespace transport contract")
	}
	for _, selector := range []*meta.LabelSelector{&nt.UDPSelector, &nt.MeshSelector} {
		sel, err := meta.LabelSelectorAsSelector(selector)
		if err != nil {
			return err
		}
		if sel.Matches(labels.Set{"linkerd.io/control-plane-ns": "os-mesh", "traffic.olares.io/protected-http": "required"}) {
			return fmt.Errorf("namespace transport includes an explicitly protected receiver")
		}
	}
	seen := map[string]bool{}
	for _, name := range c.StaticIngress {
		if c.IngressManifests[name] == "" || seen[name] {
			return fmt.Errorf("missing or duplicate ingress rule %s", name)
		}
		seen[name] = true
	}
	for _, r := range c.ReleaseMesh {
		key := r.Profile + "/" + r.Target
		if seen[key] || len(validation.IsDNS1123Label(r.Profile)) != 0 || len(validation.IsDNS1123Label(r.Target)) != 0 || len(r.Policies) == 0 {
			return fmt.Errorf("invalid release policy enrollment %q", key)
		}
		for _, name := range r.Policies {
			if name != "direct-activation" && c.MeshManifests[name] == "" {
				return fmt.Errorf("unknown mesh policy %s", name)
			}
		}
		seen[key] = true
	}
	for id, match := range c.AuthCallers {
		if len(validation.IsDNS1123Label(id)) != 0 || id == "default" || len(match) == 0 {
			return fmt.Errorf("invalid Auth caller %q", id)
		}
		for k, v := range match {
			if len(validation.IsQualifiedName(k)) != 0 || v == "" || len(validation.IsValidLabelValue(v)) != 0 || k == "linkerd.io/control-plane-ns" {
				return fmt.Errorf("invalid selector for Auth caller %q", id)
			}
		}
	}
	for name, l := range c.Listeners {
		if l.Enrollment != "" && (!(l.Enrollment == "os-platform" || l.Enrollment == "os-framework") || l.Selector["linkerd.io/control-plane-ns"] != "os-mesh" || l.Selector["traffic.olares.io/protected-http"] != "required" || len(l.Selector) < 3) {
			return fmt.Errorf("invalid enrolled mesh receiver %s", name)
		}
		if len(validation.IsDNS1123Label(name)) != 0 || l.Port < 1 || l.Port > 65535 || !validSelector(l.Selector) {
			return fmt.Errorf("invalid listener %s", name)
		}
	}
	type match struct{ listener, method, typ, path string }
	routes := map[match]string{}
	callers := map[match]map[string]bool{}
	for i, r := range c.ProtectedHTTP {
		ns, sa, ok := strings.Cut(r.Caller, "/")
		if (c.Listeners[r.Listener].Enrollment == "" && !slices.Contains([]string{"tapr-http", "auth-backend-http"}, r.Listener)) || !ok || !platformScope(ns) || len(validation.IsDNS1123Label(sa)) != 0 || sa == "default" || c.Listeners[r.Listener].Port == 0 || !validSelector(r.Selector) || r.Selector["linkerd.io/control-plane-ns"] != "" {
			return fmt.Errorf("invalid protected HTTP caller or listener for %s", r.Name)
		}
		if r.PathType == "" {
			r.PathType = "Exact"
			c.ProtectedHTTP[i] = r
		}
		if err := validateEndpoint(Endpoint{r.Name, r.Method, r.Path, r.PathType}, seen); err != nil {
			return err
		}
		key := match{r.Listener, r.Method, r.PathType, r.Path}
		if callers[key] == nil {
			callers[key] = map[string]bool{}
		} else if r.PathType != "Exact" || callers[key][r.Caller] {
			return fmt.Errorf("ambiguous HTTP match on %s", r.Listener)
		}
		callers[key][r.Caller] = true
		if name := routes[key]; name == "" || r.Name < name {
			routes[key] = r.Name
		}
	}
	// All methods from the gateway must share the exact session endpoint.
	// The release may move it, but a second endpoint is never a session check.
	verify := ""
	for _, r := range c.ProtectedHTTP {
		if r.Name == "auth-vault-verify" && r.Listener == "auth-backend-http" && r.PathType == "Exact" && r.Method == "GET" && r.Caller == "os-framework/bfl-vault" {
			verify = r.Path
		}
	}
	if verify == "" || !literalPath.MatchString(verify) || !strings.HasPrefix(verify, c.AuthProxyPrefix+"/") {
		return fmt.Errorf("missing Auth session endpoint")
	}
	gateway := map[string]bool{}
	for i, r := range c.ProtectedHTTP {
		if r.Listener == "auth-backend-http" && r.Caller == "os-gateway/app-gateway-proxy" {
			if r.Path != verify || r.PathType != "Exact" || !maps.Equal(r.Selector, c.TransportWorkloads["os-gateway.app-gateway"].Selector) {
				return fmt.Errorf("invalid gateway session grant %q", r.Name)
			}
			gateway[r.Method] = true
		}
		c.ProtectedHTTP[i].routeName = routes[match{r.Listener, r.Method, r.PathType, r.Path}]
	}
	if len(gateway) != len(httpMethods) {
		return fmt.Errorf("incomplete gateway session contract")
	}
	for _, endpoints := range c.FrameworkHTTP {
		for _, e := range endpoints {
			if err := validateEndpoint(e, seen); err != nil {
				return err
			}
		}
	}
	for name, ops := range c.MarketOperations {
		if len(validation.IsDNS1123Label(name)) != 0 || len(ops) == 0 {
			return fmt.Errorf("invalid Market operation group %s", name)
		}
		for _, op := range ops {
			if err := validateEndpoint(op.Endpoint, seen); err != nil {
				return err
			}
			if op.Method != "POST" || op.PathType != "RegularExpression" {
				return fmt.Errorf("invalid Market operation %s", op.Name)
			}
			if (op.Query.Name == "") != (op.Query.Value == "") || (op.Query.Name != "" && (len(validation.IsDNS1123Label(op.Query.Name)) != 0 || len(validation.IsDNS1123Label(op.Query.Value)) != 0)) {
				return fmt.Errorf("invalid exact query for %s", op.Name)
			}
		}
	}
	for _, r := range c.TenantAuth {
		name := strings.ReplaceAll(r.Name, "{tenant}", "tenant")
		path := strings.ReplaceAll(r.Path, "{tenant}", "tenant")
		pathKey := r.Method + " " + path
		if seen[name] || seen[pathKey] || len(validation.IsDNS1123Label(name)) != 0 || !strings.HasPrefix(path, "/") || len(r.Callers) == 0 ||
			!slices.Contains(httpMethods, r.Method) || strings.ContainsAny(path, "*?#%{}") {
			return fmt.Errorf("invalid or duplicate Auth rule %q", r.Name)
		}
		seen[name], seen[pathKey] = true, true
		for i, id := range r.Callers {
			if c.AuthCallers[id] == nil || slices.Contains(r.Callers[:i], id) {
				return fmt.Errorf("invalid Auth caller %q for %s", id, r.Name)
			}
		}
	}
	return nil
}

func validSelector(m map[string]string) bool {
	if len(m) == 0 {
		return false
	}
	for k, v := range m {
		if len(validation.IsQualifiedName(k)) != 0 || len(validation.IsValidLabelValue(v)) != 0 || v == "" {
			return false
		}
	}
	return true
}

var httpMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

func validateEndpoint(e Endpoint, seen map[string]bool) error {
	if seen[e.Name] || len(validation.IsDNS1123Label(e.Name)) != 0 || !slices.Contains(httpMethods, e.Method) {
		return fmt.Errorf("invalid or duplicate endpoint %q", e.Name)
	}
	switch e.PathType {
	case "Exact":
		if !strings.HasPrefix(e.Path, "/") || strings.ContainsAny(e.Path, "?#*%") {
			return fmt.Errorf("invalid exact path for %s", e.Name)
		}
	case "RegularExpression":
		if !strings.HasPrefix(e.Path, "^/") || !strings.HasSuffix(e.Path, "$") {
			return fmt.Errorf("unbounded path for %s", e.Name)
		}
		if _, err := regexp.Compile(e.Path); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported path type for %s", e.Name)
	}
	seen[e.Name] = true
	return nil
}
func HasReceiver(name string) bool {
	_, ok := current().Listeners[name]
	return ok
}

func Receiver(name string) Listener {
	l, ok := current().Listeners[name]
	if !ok {
		panic("unknown compiled traffic listener: " + name)
	}
	l.Selector = maps.Clone(l.Selector)
	return l
}
func ProtectedCalls(listener string) []HTTPCall {
	var calls []HTTPCall
	for _, c := range current().ProtectedHTTP {
		if c.Listener == listener {
			c.Selector = maps.Clone(c.Selector)
			calls = append(calls, c)
		}
	}
	return calls
}

func FrameworkHTTP(group string) []Endpoint { return slices.Clone(current().FrameworkHTTP[group]) }
func MarketGroups() []string                { return slices.Sorted(maps.Keys(current().MarketOperations)) }
func MarketOperations(group string) []MarketOperation {
	return slices.Clone(current().MarketOperations[group])
}
func IngressManifest(name string) string { return current().IngressManifests[name] }
func IngressNames() []string             { return slices.Sorted(maps.Keys(current().IngressManifests)) }
func MeshManifest(name string) string {
	value := current().MeshManifests[name]
	if definition, ok := strings.CutPrefix(value, "definition:"); ok {
		return definition
	}

	return value
}
func MeshNames() []string { return slices.Sorted(maps.Keys(current().MeshManifests)) }

func Activation() string               { return current().Activation }
func StaticIngress() []string          { return slices.Clone(current().StaticIngress) }
func ClusterUDP(namespace string) bool { return slices.Contains(current().ClusterUDP, namespace) }

func ReleasePolicies(profile, source, target string) []string {
	tenant, hasTenant := strings.CutPrefix(source, "user-space-")
	if profile == "os-framework" {
		if source != profile {
			return nil
		}
	} else if !hasTenant || len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0 {
		return nil
	}
	for _, r := range current().ReleaseMesh {
		if r.Profile != profile {
			continue
		}
		dest := r.Target
		switch dest {
		case "tenant-space":
			dest = "user-space-" + tenant
		case "tenant-system":
			dest = "user-system-" + tenant
		}
		if dest == target {
			return slices.Clone(r.Policies)
		}
	}
	return nil
}

// TenantAuth resolves tenant-specific routes only for a validated tenant. An
// empty tenant selects the shared listeners, without binding identities.
func TenantAuth(tenant string) []AuthRule {
	if tenant != "" && (len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0) {
		return nil
	}
	var result []AuthRule
	for _, r := range current().TenantAuth {
		if tenant == "" && strings.Contains(r.Name, "{tenant}") {
			continue
		}
		r.Name = strings.ReplaceAll(r.Name, "{tenant}", tenant)
		r.Path = strings.ReplaceAll(r.Path, "{tenant}", tenant)
		r.Callers = slices.Clone(r.Callers)
		result = append(result, r)
	}
	return result
}

// AuthPeers derives L4 workload selectors from identities actually used by an
// HTTP grant. Removing the final grant for an identity also removes its peer.
func AuthPeers(tenant string) []map[string]string {
	seen := map[string]bool{}
	var peers []map[string]string
	for _, r := range TenantAuth(tenant) {
		for _, id := range r.Callers {
			if !seen[id] {
				peers = append(peers, maps.Clone(current().AuthCallers[id]))
				seen[id] = true
			}
		}
	}
	return peers
}

func ProxyPort() int32      { return current().NamespaceTransport.ProxyPort }
func OpenNamespace() string { return current().NamespaceTransport.OpenNamespace }
func NamespaceTransport() (int32, meta.LabelSelector, meta.LabelSelector) {
	t := &current().NamespaceTransport
	return t.ProxyPort, *t.UDPSelector.DeepCopy(), *t.MeshSelector.DeepCopy()
}

// AdditionalReceivers are installed only under an existing platform enrollment.
func AdditionalReceivers(namespace string) []string {
	var names []string
	for name, l := range current().Listeners {
		if l.Enrollment != "" && l.Enrollment == namespace {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func AutomaticApproval() Approval {
	a := current().DefaultApproval
	a.RequirePlatformReview = slices.Clone(a.RequirePlatformReview)
	return a
}

func Wizard() WizardRule { return current().WizardBootstrap }
func LegacyTAPR() TAPRLegacy {
	t := current().LegacyTAPR

	t.Operations = slices.Clone(t.Operations)
	return t
}

// FrameworkPrincipal resolves the reviewed ServiceAccount. An unresolved tenant cannot produce a grant.
func FrameworkPrincipal(role, tenant string) (string, string) {
	value, ok := current().FrameworkPrincipals[role]
	if !ok {
		panic("unknown framework principal: " + role)
	}
	ns, sa, _ := strings.Cut(value, "/")
	if ns == "tenant-space" || ns == "tenant-system" {
		if len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0 {
			return "", ""
		}
		ns = "user-" + strings.TrimPrefix(ns, "tenant-") + "-" + tenant
	}
	return ns, sa
}
func LegacyMarketPrefix() string { return current().LegacyMarketPrefix }

func UsesTemplate(name string) bool {
	if live.Load() == nil {
		return IsDynamicProfile(name)
	}
	return strings.HasPrefix(current().MeshManifests[name], "definition:")
}

// PlatformFiles returns the CR-owned policy once the process has loaded a revision.
func PlatformFiles() (FilesProfile, bool) {
	c := live.Load()
	if c == nil {
		return FilesProfile{}, false
	}
	return c.Files, true
}
