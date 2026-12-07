package frameworkmesh

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

const FrameworkRecord = "olares-framework-policy"
const PlatformRecord = "olares-platform-policy"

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

var filesPath = regexp.MustCompile("^/[A-Za-z0-9_~-]+(/[A-Za-z0-9_~-]+)*$")

func (f FilesProfile) Objects() ([]unstructured.Unstructured, error) {
	s := server("files-backend-http", 80, map[string]any{"app": "files"})
	if !f.Enforce {
		if len(f.Grants) > 0 {
			return nil, fmt.Errorf("Files grants require an enrolled listener")
		}
		s.Object["spec"].(map[string]any)["accessPolicy"] = "cluster-authenticated"
	}
	var out []unstructured.Unstructured
	seen := map[string]bool{}
	for _, g := range f.Grants {
		typ := g.PathType
		if typ == "" {
			typ = "Exact"
		}
		match := g.Method + " " + typ + " " + g.Path
		if !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, g.Method) || !filesPath.MatchString(g.Path) || typ != "Exact" && typ != "PathPrefix" || seen[match] || len(g.Callers) == 0 {
			return nil, fmt.Errorf("invalid Files grant %q", match)
		}
		seen[match] = true
		callers := map[Caller]bool{}
		var ids []any
		for _, c := range g.Callers {
			if len(validation.IsDNS1123Label(c.Namespace)) != 0 || len(validation.IsDNS1123Label(c.Name)) != 0 || callers[c] {
				return nil, fmt.Errorf("invalid Files caller for %q", match)
			}
			callers[c] = true
			ids = append(ids, serviceAccount(c.Namespace, c.Name))
		}
		hash := sha256.Sum256([]byte(match))
		name := fmt.Sprintf("files-http-%x", hash[:12])
		out = append(out, routeObjects("files-backend-http", name, []any{httpMatch(g.Method, g.Path, typ, "")}, ids)...)
	}
	return append(out, s), nil
}

// VaultClients contains only legacy proxies without a launcher-owned grant.
func VaultObjects(postOnly bool, legacyTenants []string) ([]unstructured.Unstructured, error) {
	method := ""
	if postOnly {
		method = "POST"
	}
	const name = "vault-public-rpc"
	route := routeObjects(name, name, []any{httpMatch(method, "/server", "Exact", ""), httpMatch(method, "/server/", "Exact", "")}, nil)[0]
	out := []unstructured.Unstructured{route}
	for _, tenant := range legacyTenants {
		if !validTenant(tenant) {
			return nil, fmt.Errorf("invalid Vault tenant %q", tenant)
		}
		id := "vault-rpc-existing-" + tenant
		access := routeObjects(name, id, nil, []any{serviceAccount("user-system-"+tenant, "bytetrade-sys-ops")})
		access[2].Object["spec"].(map[string]any)["targetRef"].(map[string]any)["name"] = name
		out = append(out, access[1:]...)
	}
	return append(out, server(name, 3000, map[string]any{"app": "vault-server"})), nil
}

func TAPRObjects(retired bool) []unstructured.Unstructured {
	const listener = "tapr-http"
	out := routeObjects(listener, "tapr-request-info", []any{httpMatch("POST", "/middleware/v1/request/info", "Exact", "")}, []any{serviceAccount(Namespace, "os-internal")})
	if !retired {
		matches := []any{httpMatch("GET", "/middleware/v1", "PathPrefix", "")}
		for _, db := range []string{"postgres", "mongodb", "redis", "zinc", "nats", "minio", "rabbitmq", "elasticsearch", "mariadb", "mysql", "clickhouse"} {
			for _, op := range []string{"scale", "password"} {
				matches = append(matches, httpMatch("POST", "/middleware/v1/"+db+"/"+op, "Exact", ""))
			}
		}
		control := routeObjects(listener, "tapr-control-hub", matches, nil)
		control[1].Object["spec"] = map[string]any{"identities": []any{"*.serviceaccount.identity.linkerd.cluster.local"}}
		out = append(out, control...)
	}
	out = append(out, server(listener, 9080, map[string]any{"app": "tapr-middleware", "traffic.olares.io/tapr-http-mesh": "required"}))
	for i := range out {
		out[i].SetNamespace("os-platform")
	}
	return out
}

func (f Framework) Objects() ([]unstructured.Unstructured, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return f.compile()
}

// Principal is read from Kubernetes User metadata. A re-created account must
// never inherit a former user's explicit write or Vault grants.
type Principal struct {
	UID  string
	Role string
}

func (f Framework) LiveObjects(users map[string]Principal) ([]unstructured.Unstructured, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	eligible := make(map[string]bool, len(f.Tenants))
	tenants := make([]Tenant, 0, len(f.Tenants))
	for _, t := range f.Tenants {
		user, exists := users[t.Name]
		if exists && user.UID == "" {
			continue // An account undergoing deletion cannot authorize a caller.
		}
		if t.UserUID == "" {
			// On cold install the single owner is known before IAM exists.
			if len(f.Tenants) != 1 || !t.Provisioner || t.EnvironmentWriter || t.MarketWriter {
				return nil, fmt.Errorf("unbound tenant %q in framework inventory", t.Name)
			}
			if user.UID != "" && user.Role != "owner" {
				continue
			}
		} else if t.UserUID != user.UID {
			continue
		}
		if user.UID != "" && user.Role != "owner" && user.Role != "admin" {
			t.Provisioner = false
		}
		tenants = append(tenants, t)
		eligible[t.Name] = true
	}
	f.Tenants = tenants
	f.VaultClients = slices.DeleteFunc(slices.Clone(f.VaultClients), func(t string) bool { return !eligible[t] })
	return f.compile()
}

func (f Framework) compile() ([]unstructured.Unstructured, error) {
	files, err := f.Files.Objects()
	if err != nil {
		return nil, err
	}
	var vault []unstructured.Unstructured
	if f.DirectAuth {
		// Native activation HTTP routes and grants are projected from the release catalog.
		vault = []unstructured.Unstructured{server("vault-public-rpc", 3000, map[string]any{"app": "vault-server"})}
	} else {
		vault, err = VaultObjects(f.VaultPostOnly, f.VaultClients)
		if err != nil {
			return nil, err
		}
	}
	objects := slices.Concat(f.appObjects(), f.marketObjects(), files, vault)
	if f.DirectAuth {
		objects = append(objects, VerificationServer())
		objects = append(objects, tenantAuthListeners()...)
	}
	return objects, nil
}
