package frameworkmesh

import (
	"fmt"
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
const apiPath = "/app-service/v1"
const appPath = "^/app-service/v1/apps/[a-z0-9]([a-z0-9-]*[a-z0-9])?"

type endpoint struct{ name, method, path, pathType string }

var statusEndpoints = []endpoint{
	{"market-image-info", "POST", "/apps/image-info", "Exact"},
	{"market-status-user", "GET", "/user-info", "Exact"},
	{"market-status-user-resource", "GET", "/user/resource", "Exact"},
	{"market-status-cluster-resource", "GET", "/cluster/resource", "Exact"},
	{"market-status-version", "GET", "/terminus/version", "Exact"},
}

var marketBootstrap = []endpoint{
	{"market-chart-admins", "GET", "/users/admins", "Exact"},
	{"market-cluster-apps", "GET", "/all/apps", "Exact"},
	{"market-chart-values", "GET", "/apps/oamvalues", "Exact"},
}

var tenantSettings = []endpoint{
	{"settings-apps", "GET", "/app-service/v1/apps", "Exact"},
	{"settings-app-env", "GET", appPath + "/env$", "RegularExpression"},
	{"control-hub-apps", "GET", "/app-service/v1/control-hub/apps", "Exact"},
	{"settings-compute", "GET", "/app-service/v1/compute-resources", "Exact"},
	{"settings-system-envs", "GET", "/app-service/v1/systemenvs", "Exact"},
	{"settings-user-envs", "GET", "/app-service/v1/userenvs", "Exact"},
	{"settings-app-permissions", "GET", "^/app-service/v1/perms/[a-z0-9]([a-z0-9-]*[a-z0-9])?$", "RegularExpression"},
	{"settings-app-providers", "GET", "^/app-service/v1/apps/provider-registry/[a-z0-9]([a-z0-9-]*[a-z0-9])?$", "RegularExpression"},
	{"settings-app-entrance-reads", "GET", "^/app-service/v1/applications/[a-z0-9]([a-z0-9-]*[a-z0-9])?/(entrances|setup)$", "RegularExpression"},
	{"settings-attachments", "GET", "^/app-service/v1/applications/[a-z0-9][a-z0-9-]*/(attachments|attachment-capabilities|device-inventory)$", "RegularExpression"},
	{"settings-device-inventory", "GET", "/app-service/v1/hardware/device-inventory", "Exact"},
	{"app-env-remote-options", "POST", "/app-service/v1/appenv/remote-options-proxy", "Exact"},
	{"users", "GET", "/app-service/v1/users", "Exact"},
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
	market := []any{serviceAccount(Namespace, "market-sa")}
	add := func(e endpoint, users []any) {
		out = append(out, routeObjects(apiServer, e.name, []any{httpMatch(e.method, apiPath+e.path, e.pathType, "")}, users)...)
	}
	for _, e := range statusEndpoints {
		add(e, market)
	}
	if f.Phase != Prepared && f.Phase != LegacyPreparedMarket {
		add(endpoint{"settings-system-envs-gateway-save", "PUT", "/settings/systemenvs", "Exact"}, []any{serviceAccount("os-gateway", "app-gateway-proxy")})
	}
	if f.Phase == LegacyPreparedMarket || f.Phase == PreparedMarket || f.Phase == StrictMarket {
		for _, e := range marketBootstrap {
			add(e, market)
		}
	}
	for _, t := range f.Tenants {
		out = append(out, tenantAPI(t, f.DirectAuth)...)
	}
	return append(out, server(apiServer, 6755, map[string]any{"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required"}))
}

func tenantAPI(t Tenant, direct bool) []unstructured.Unstructured {
	var out []unstructured.Unstructured
	proxy := []any{serviceAccount("user-system-"+t.Name, "bytetrade-sys-ops")}
	if direct {
		proxy = []any{serviceAccount("user-space-"+t.Name, "system-frontend")}
	}
	market := serviceAccount(Namespace, "market-sa")
	add := func(name string, matches []any, identities []any) {
		out = append(out, routeObjects(apiServer, name+"-"+t.Name, matches, identities)...)
	}
	readers := proxy
	if t.MarketWriter {
		readers = append([]any{proxy[0]}, market)
	}
	add("market-app-progress", []any{httpMatch("GET", appPath+"/status$", "RegularExpression", t.Name)}, readers)
	if t.MarketWriter {
		for _, group := range []struct {
			name    string
			actions []string
		}{{"market-lifecycle", []string{"install", "upgrade", "uninstall", "cancel"}}, {"market-runtime", []string{"suspend", "resume"}}} {
			var matches []any
			for _, action := range group.actions {
				m := httpMatch("POST", appPath+"/"+action+"$", "RegularExpression", t.Name)
				if action == "cancel" {
					m["queryParams"] = []any{map[string]any{"type": "Exact", "name": "type", "value": "operate"}}
				}
				matches = append(matches, m)
			}
			add(group.name, matches, []any{market})
		}
	}
	if !direct {
		add("user-apps", []any{httpMatch("GET", apiPath+"/user-apps/"+t.Name, "Exact", "")}, proxy)
	}
	out = append(out, tenantSettingsObjects(t.Name, proxy)...)
	if t.EnvironmentWriter {
		add("settings-system-envs-save", []any{httpMatch("PUT", apiPath+"/systemenvs", "Exact", t.Name)}, proxy)
	}
	if t.Provisioner {
		const user = "^/app-service/v1/users/[a-z0-9]([a-z0-9-]*[a-z0-9])?"
		for _, e := range []endpoint{{"settings-user-create", "POST", apiPath + "/users", "Exact"}, {"settings-user-create-status", "GET", user + "/status$", "RegularExpression"}, {"settings-user-delete", "DELETE", user + "$", "RegularExpression"}} {
			add(e.name, []any{httpMatch(e.method, e.path, e.pathType, t.Name)}, proxy)
		}
	}
	return out
}

// DirectTenantSettings is the baseline desktop API contract for a live tenant.
func DirectTenantSettings(tenant string) ([]unstructured.Unstructured, error) {
	if !validTenant(tenant) {
		return nil, fmt.Errorf("invalid tenant for desktop settings")
	}
	return tenantSettingsObjects(tenant, []any{serviceAccount("user-space-"+tenant, "system-frontend")}), nil
}

func tenantSettingsObjects(tenant string, callers []any) []unstructured.Unstructured {
	var out []unstructured.Unstructured
	add := func(e endpoint) {
		out = append(out, routeObjects(apiServer, e.name+"-"+tenant, []any{httpMatch(e.method, e.path, e.pathType, tenant)}, callers)...)
	}
	for _, e := range tenantSettings {
		add(e)
	}
	if tenant != "admins" {
		add(endpoint{"settings-user", "GET", apiPath + "/users/" + tenant, "Exact"})
	}
	return out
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
	out := routeObjects("market-chart-repository", "market-chart-read", []any{
		httpMatch("GET", "/static-index.yaml", "Exact", ""), httpMatch("GET", `^/charts/[A-Za-z0-9][A-Za-z0-9._+-]*\.tgz$`, "RegularExpression", ""),
	}, []any{serviceAccount(Namespace, "os-internal")})
	for _, t := range f.Tenants {
		if !t.MarketReader {
			continue
		}
		sa := serviceAccount("user-system-"+t.Name, "bytetrade-sys-ops")
		directory := []any{serviceAccount(Namespace, "provider-sa")}
		if !f.DirectAuth {
			out = append(out, routeObjects("market-backend", "market-provider-"+t.Name, []any{httpMatch("", "/app-store/api/v2", "PathPrefix", t.Name)}, []any{sa})...)
			directory = append(directory, sa)
		}
		// In direct mode the desktop grant belongs to the activated IAM User.
		out = append(out, routeObjects("market-backend", "market-model-directory-"+t.Name, []any{httpMatch("GET", "/app-store/api/v2/llm-providers", "Exact", t.Name), httpMatch("GET", "/app-store/api/v2/installed-apps", "Exact", t.Name)}, directory)...)
	}
	selector := map[string]any{"app": "appstore", "traffic.olares.io/market-backend-mtls": "required"}
	return append(out, server("market-backend", 8080, selector), server("market-chart-repository", 82, selector))
}

// desktopMarketMatches is the browser contract on the active tenant's Market route.
func desktopMarketMatches(tenant string, writer bool) []any {
	const base = "/app-store/api/v2"
	var matches []any
	for _, path := range []string{"/market/data", "/market/state", "/market/statesimple", "/market/pages", "/market/categories", "/market/search"} {
		matches = append(matches, httpMatch("GET", base+path, "Exact", tenant))
	}
	matches = append(matches, httpMatch("POST", base+"/apps", "Exact", tenant))
	if writer {
		matches = append(matches, httpMatch("POST", "^"+base+"/apps/[a-z0-9][a-z0-9-]*/install$", "RegularExpression", tenant))
	}
	return matches
}

// DesktopMarketGrant binds the reviewed routes to one tenant frontend.
func DesktopMarketGrant(tenant string, writer bool) []unstructured.Unstructured {
	return routeObjects("market-backend", "market-desktop-"+tenant, desktopMarketMatches(tenant, writer), []any{serviceAccount("user-space-"+tenant, "system-frontend")})
}

// DesktopMarketReceiver verifies the deny listener, accepted route and exact tenant identity
// before adding cross-namespace transport. Withdrawal of any component closes transport.
func DesktopMarketReceiver(tenant string, read func(kind, name string) (*unstructured.Unstructured, error)) bool {
	if !validTenant(tenant) {
		return false
	}
	const parent = "market-backend"
	listener := server(parent, 8080, map[string]any{"app": "appstore", "traffic.olares.io/market-backend-mtls": "required"})
	for _, writer := range []bool{false, true} {
		if checkReceiver(parent, append(DesktopMarketGrant(tenant, writer), listener), read) == nil {
			return true
		}
	}
	return false
}
