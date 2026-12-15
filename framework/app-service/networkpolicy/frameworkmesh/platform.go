package frameworkmesh

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

const FrameworkRecord = "olares-framework-policy"
const PlatformRecord = "olares-platform-policy"

type Caller = rules.Caller
type FilesGrant = rules.FilesGrant
type FilesProfile rules.FilesProfile

var filesPath = regexp.MustCompile("^/[A-Za-z0-9_~-]+(/[A-Za-z0-9_~-]+)*$")

func (f FilesProfile) Objects() ([]unstructured.Unstructured, error) {
	grants, err := f.compileGrants()
	if err != nil {
		return nil, err
	}
	s := listener("files-backend-http")
	if !f.Enforce {
		s.Object["spec"].(map[string]any)["accessPolicy"] = "cluster-authenticated"
	}
	return append(grants, s), nil
}

func (f FilesProfile) Validate() error {
	_, err := f.compileGrants()
	return err
}

func (f FilesProfile) compileGrants() ([]unstructured.Unstructured, error) {
	if !f.Enforce && len(f.Grants) > 0 {
		return nil, fmt.Errorf("Files grants require an enrolled listener")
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
	return out, nil
}

// VaultClients contains only legacy proxies without a launcher-owned grant.
func VaultObjects(postOnly bool, legacyTenants []string) ([]unstructured.Unstructured, error) {
	r := activationVault()
	if !postOnly {
		r.Methods = []string{""}
	}
	var matches []any
	for _, p := range r.Paths {
		for _, m := range r.Methods {
			matches = append(matches, httpMatch(m, p, "Exact", ""))
		}
	}
	name := r.Parent
	route := routeObjects(name, r.MeshName, matches, nil)[0]
	out := []unstructured.Unstructured{route}
	for _, tenant := range legacyTenants {
		if !validTenant(tenant) {
			return nil, fmt.Errorf("invalid Vault tenant %q", tenant)
		}
		id := "vault-rpc-existing-" + tenant
		access := routeObjects(name, id, nil, []any{principal("legacy-proxy", tenant)})
		access[2].Object["spec"].(map[string]any)["targetRef"].(map[string]any)["name"] = name
		out = append(out, access[1:]...)
	}
	return append(out, listener(name)), nil
}

func TAPRObjects(retired bool) []unstructured.Unstructured {
	const parent = "tapr-http"
	out := protectedCalls(parent)
	if !retired {
		legacy := rules.LegacyTAPR()
		var matches []any
		for _, op := range legacy.Operations {
			matches = append(matches, httpMatch(op.Method, op.Path, op.PathType, ""))
		}
		control := routeObjects(parent, "tapr-control-hub", matches, nil)
		control[1].Object["spec"] = map[string]any{"identities": []any{legacy.Identity}}
		out = append(out, control...)
	}
	out = append(out, listener(parent))
	for i := range out {
		out[i].SetNamespace("os-platform")
	}
	return append(out, additionalReceivers("os-platform")...)
}

func additionalReceivers(namespace string) []unstructured.Unstructured {
	var out []unstructured.Unstructured
	for _, name := range rules.AdditionalReceivers(namespace) {
		objects := append(protectedCalls(name), listener(name))
		for i := range objects {
			objects[i].SetNamespace(namespace)
		}
		out = append(out, objects...)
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
	if settings, loaded := rules.PlatformFiles(); loaded {
		f.Files = FilesProfile(settings)
	}
	files, err := f.Files.Objects()
	if err != nil {
		return nil, err
	}
	var vault []unstructured.Unstructured
	if f.DirectAuth {
		// Native activation HTTP routes and grants are projected from the release catalog.
		vault = []unstructured.Unstructured{listener("vault-public-rpc")}
	} else {
		vault, err = VaultObjects(f.VaultPostOnly, f.VaultClients)
		if err != nil {
			return nil, err
		}
	}
	objects := slices.Concat(f.appObjects(), f.marketObjects(), files, vault, additionalReceivers(Namespace))
	if f.DirectAuth {
		objects = append(objects, tenantAuthListeners()...)
		if rules.HasReceiver("files-lifecycle-http") {
			objects = append(objects, listener("files-lifecycle-http"))
			for _, e := range rules.FrameworkHTTP("files-lifecycle") {
				objects = append(objects, routeObjects("files-lifecycle-http", e.Name, []any{httpMatch(e.Method, e.Path, e.PathType, "")}, []any{principal("app-service", "")})...)
			}
		}
		if rules.HasReceiver("files-desktop-http") {
			objects = append(objects, listener("files-desktop-http"))
		}
	}
	return objects, nil
}
