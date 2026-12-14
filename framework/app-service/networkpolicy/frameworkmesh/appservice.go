package frameworkmesh

import (
	"fmt"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	Prepared             = "prepared"
	StrictAPI            = "strict-api"
	LegacyPreparedMarket = "market-before-api"
	PreparedMarket       = "prepared-market"
	StrictMarket         = "strict-market"
)

type Tenant struct {
	Name              string `json:"name"`
	UserUID           string `json:"userUID,omitempty"`
	Provisioner       bool   `json:"provisioner,omitempty"`
	EnvironmentWriter bool   `json:"environmentWriter,omitempty"`
	MarketReader      bool   `json:"marketReader,omitempty"`
	MarketWriter      bool   `json:"marketWriter,omitempty"`
}

type Framework struct {
	DirectAuth    bool         `json:"directAuth,omitempty"`
	Files         FilesProfile `json:"files"`
	VaultPostOnly bool         `json:"vaultPostOnly,omitempty"`
	VaultClients  []string     `json:"vaultClients,omitempty"`
	Phase         string       `json:"phase"`
	Tenants       []Tenant     `json:"tenants"`
}

const apiServer = "app-service-api"

type endpoint = rules.Endpoint

func principal(role, tenant string) map[string]any {
	return serviceAccount(rules.FrameworkPrincipal(role, tenant))
}

func (f Framework) Validate() error {
	switch f.Phase {
	case Prepared, StrictAPI, LegacyPreparedMarket, PreparedMarket, StrictMarket:
	default:
		return fmt.Errorf("unknown framework rollout phase %q", f.Phase)
	}
	if len(f.Tenants) == 0 {
		return fmt.Errorf("missing framework tenant inventory")
	}
	seen := map[string]bool{}
	for _, t := range f.Tenants {
		if !validTenant(t.Name) || seen[t.Name] {
			return fmt.Errorf("invalid or duplicate tenant %q", t.Name)
		}
		if t.MarketWriter && (!t.MarketReader || f.Phase != StrictMarket) {
			return fmt.Errorf("Market write enrollment requires strict Market for %s", t.Name)
		}
		seen[t.Name] = true
	}
	return nil
}

func (f Framework) AppObjects() ([]unstructured.Unstructured, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return f.appObjects(), nil
}

func (f Framework) appObjects() []unstructured.Unstructured {
	out := []unstructured.Unstructured{}
	market := []any{principal("market", "")}
	add := func(e endpoint, users []any) {
		out = append(out, routeObjects(apiServer, e.Name, []any{httpMatch(e.Method, e.Path, e.PathType, "")}, users)...)
	}
	for _, e := range rules.FrameworkHTTP("market-status") {
		add(e, market)
	}
	if f.Phase != Prepared && f.Phase != LegacyPreparedMarket {
		for _, e := range rules.FrameworkHTTP("gateway-settings") {
			add(e, []any{principal("gateway", "")})
		}
	}
	if f.Phase == LegacyPreparedMarket || f.Phase == PreparedMarket || f.Phase == StrictMarket {
		for _, e := range rules.FrameworkHTTP("market-bootstrap") {
			add(e, market)
		}
	}
	for _, t := range f.Tenants {
		out = append(out, tenantAPI(t, f.DirectAuth)...)
	}
	return append(out, listener(apiServer))
}

func tenantAPI(t Tenant, direct bool) []unstructured.Unstructured {
	var out []unstructured.Unstructured
	proxy := []any{principal("legacy-proxy", t.Name)}
	if direct {
		proxy = []any{principal("desktop", t.Name)}
	}
	market := principal("market", "")
	add := func(name string, matches []any, identities []any) {
		out = append(out, routeObjects(apiServer, name+"-"+t.Name, matches, identities)...)
	}
	addGroup := func(group, headerTenant string, ids []any) {
		for _, e := range rules.FrameworkHTTP(group) {
			add(e.Name, []any{httpMatch(e.Method, strings.ReplaceAll(e.Path, "{tenant}", t.Name), e.PathType, headerTenant)}, ids)
		}
	}
	readers := proxy
	if t.MarketWriter {
		readers = append([]any{proxy[0]}, market)
	}
	addGroup("tenant-progress", t.Name, readers)
	if t.MarketWriter {
		for _, group := range rules.MarketGroups() {
			out = append(out, MarketLifecycleGrant(t.Name, group)...)
		}
	}
	if !direct {
		addGroup("legacy-user-apps", "", proxy)
	}
	out = append(out, tenantSettingsObjects(t.Name, proxy, direct)...)
	if t.EnvironmentWriter {
		addGroup("tenant-environment-writer", t.Name, proxy)
	}
	if t.Provisioner {
		addGroup("tenant-provisioner", t.Name, proxy)
	}
	return out
}

// DirectTenantSettings is the baseline desktop API contract for a live tenant.
func DirectTenantSettings(tenant string) ([]unstructured.Unstructured, error) {
	if !validTenant(tenant) {
		return nil, fmt.Errorf("invalid tenant for desktop settings")
	}
	return tenantSettingsObjects(tenant, []any{principal("desktop", tenant)}, true), nil
}

func tenantSettingsObjects(tenant string, callers []any, direct bool) []unstructured.Unstructured {
	var out []unstructured.Unstructured
	desktopNamespace, desktopServiceAccount := rules.FrameworkPrincipal("desktop", tenant)
	bindDesktopRead := direct && desktopNamespace == "user-space-"+tenant && desktopServiceAccount == desktopAccount
	add := func(e endpoint, bindIdentity bool) {
		match := httpMatch(e.Method, e.Path, e.PathType, tenant)
		objects := routeObjects(apiServer, e.Name+"-"+tenant, []any{match}, callers)
		if bindDesktopRead && bindIdentity {
			// Bind the caller to the tenant from the inbound peer and independently
			// require the same ServiceAccount before supplying that identity.
			match["headers"] = []any{map[string]any{
				"name": "l5d-client-id", "type": "Exact", "value": desktopPeerIdentity(tenant),
			}}
			rule := objects[0].Object["spec"].(map[string]any)["rules"].([]any)[0].(map[string]any)
			rule["filters"] = []any{setTenantHeader(tenant)}
		}
		out = append(out, objects...)
	}
	for _, e := range rules.FrameworkHTTP("tenant-settings") {
		if !direct && (e.Name == "settings-app-workloads" || e.Name == "settings-inventory-nodes" || strings.HasPrefix(e.Name, "ext-")) {
			continue
		}
		add(e, legacyDesktopRead(e) || strings.HasPrefix(e.Name, "ext-"))
	}
	if direct {
		for _, e := range rules.FrameworkHTTP("desktop-hami") {
			add(e, true)
		}
		for _, e := range rules.FrameworkHTTP("desktop-headscale") {
			add(e, true)
		}
	}
	if tenant != "admins" {
		for _, e := range rules.FrameworkHTTP("settings-user") {
			e.Path = strings.ReplaceAll(e.Path, "{tenant}", tenant)
			add(e, false)
		}
	}
	return out
}

func legacyDesktopRead(e endpoint) bool {
	if e.Method != "GET" || e.PathType != "Exact" {
		return false
	}
	switch e.Path {
	case "/app-service/v1/users", "/app-service/v1/compute-resources", "/app-service/v1/systemenvs":
		return true
	default:
		return false
	}
}

func (f Framework) MarketObjects() ([]unstructured.Unstructured, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return f.marketObjects(), nil
}

func (f Framework) marketObjects() []unstructured.Unstructured {
	if f.Phase != LegacyPreparedMarket && f.Phase != PreparedMarket && f.Phase != StrictMarket {
		return nil
	}
	var out []unstructured.Unstructured
	if matches := groupMatches("market-chart", ""); len(matches) > 0 {
		installer := principal("app-service", "")
		if !f.DirectAuth {
			// A legacy handoff compares the identity of the already deployed reader.
			installer = serviceAccount(Namespace, "os-internal")
		}
		out = routeObjects("market-chart-repository", "market-chart-read", matches, []any{installer})
	}
	for _, t := range f.Tenants {
		if !t.MarketReader {
			continue
		}
		out = append(out, MarketDirectoryGrants(t.Name, f.DirectAuth)...)
	}
	return append(out, listener("market-backend"), listener("market-chart-repository"))
}

func groupMatches(group, tenant string) []any {
	var matches []any
	for _, e := range rules.FrameworkHTTP(group) {
		matches = append(matches, httpMatch(e.Method, e.Path, e.PathType, tenant))
	}
	return matches
}

// MarketDirectoryGrants is shared by the installer enrollment and activated IAM users.
func MarketDirectoryGrants(tenant string, direct bool) []unstructured.Unstructured {
	if !validTenant(tenant) {
		return nil
	}
	var out []unstructured.Unstructured
	directory := []any{principal("provider", "")}
	if !direct {
		proxy := principal("legacy-proxy", tenant)
		out = append(out, routeObjects("market-backend", "market-provider-"+tenant, []any{httpMatch("", rules.LegacyMarketPrefix(), "PathPrefix", tenant)}, []any{proxy})...)
		directory = append(directory, proxy)
	}
	if matches := groupMatches("market-directory", tenant); len(matches) > 0 {
		out = append(out, routeObjects("market-backend", "market-model-directory-"+tenant, matches, directory)...)
	}
	return out
}

func desktopMarketMatches(tenant string, writer bool) []any {
	matches := groupMatches("market-desktop-read", tenant)
	if writer {
		matches = append(matches, groupMatches("market-desktop-write", tenant)...)
	}
	return matches
}

func MarketLifecycleGrant(tenant, group string) []unstructured.Unstructured {
	ops := rules.MarketOperations(group)
	if !validTenant(tenant) || len(ops) == 0 {
		return nil
	}
	var matches []any
	for _, op := range ops {
		m := httpMatch(op.Method, op.Path, op.PathType, tenant)
		if op.Query.Name != "" {
			m["queryParams"] = []any{map[string]any{"type": "Exact", "name": op.Query.Name, "value": op.Query.Value}}
		}
		matches = append(matches, m)
	}
	return routeObjects(apiServer, group+"-"+tenant, matches, []any{principal("market", "")})
}

// DesktopMarketGrant binds the reviewed routes to one tenant frontend.
func DesktopMarketGrant(tenant string, writer bool) []unstructured.Unstructured {
	matches := desktopMarketMatches(tenant, writer)
	if !validTenant(tenant) || len(matches) == 0 {
		return nil
	}
	return routeObjects("market-backend", "market-desktop-"+tenant, matches, []any{principal("desktop", tenant)})
}

// DesktopMarketReceiver verifies the deny listener, accepted route and exact tenant identity
// before adding cross-namespace transport. Withdrawal of any component closes transport.
func DesktopMarketReceiver(tenant string, read func(kind, name string) (*unstructured.Unstructured, error)) bool {
	if !validTenant(tenant) {
		return false
	}
	const parent = "market-backend"
	listener := listener(parent)
	for _, writer := range []bool{false, true} {
		objects := DesktopMarketGrant(tenant, writer)
		if len(objects) > 0 && checkReceiver(parent, append(objects, listener), read) == nil {
			return true
		}
	}
	return false
}
