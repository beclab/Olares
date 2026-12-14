package bundle

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	rbac "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	strictjson "sigs.k8s.io/json"
)

// This first comparison covers only the Desktop contribution to the shared
// Infisical listener. Provider, Integration and events retain their own grants.
type secretsSpec struct {
	Service   string                     `json:"service"`
	Listeners map[string]secretsListener `json:"listeners"`
	Groups    map[string]endpointGroup   `json:"endpointGroups"`
	Access    []desktopAccess            `json:"accessRules"`
}

type secretsListener struct {
	Namespace           string            `json:"namespace"`
	Service             string            `json:"service"`
	Selector            map[string]string `json:"selector"`
	Port                int               `json:"port"`
	Forwarding          string            `json:"forwarding"`
	RequirePlatformMesh bool              `json:"requirePlatformMesh"`
}

type endpointGroup struct {
	Method   string   `json:"method"`
	PathType string   `json:"pathType"`
	Paths    []string `json:"paths"`
}

type desktopAccess struct {
	ID          string            `json:"id"`
	Scope       string            `json:"scope"`
	CallerRef   string            `json:"callerRef"`
	ListenerRef string            `json:"listenerRef"`
	Hostname    string            `json:"hostname"`
	Groups      []string          `json:"endpointGroups"`
	Query       map[string]string `json:"queryEquals"`
	Binding     string            `json:"identityBinding"`
	Require     []requirement     `json:"require"`
}

type requirement struct {
	Type  string `json:"type"`
	Ref   string `json:"ref"`
	Match string `json:"match"`
}

var secretPath = regexp.MustCompile(`^/[a-zA-Z][a-zA-Z0-9_-]{0,127}$`)

// SecretsPolicy is the checked, exact-match subset supported by the preview.
// Reject unsupported conditions rather than silently dropping a restriction.
type SecretsPolicy struct {
	version Version
	byURL   map[string]string
}

// DesktopSecrets accepts only the reviewed receiver profile. The policy
// chooses operations, but cannot select a destination, trust domain or tenant.
func (s Snapshot) DesktopSecrets() (SecretsPolicy, error) {
	raw, ok := s.Service("secrets")
	if !ok {
		return SecretsPolicy{}, fmt.Errorf("no selected secrets service")
	}
	var spec secretsSpec
	problems, err := strictjson.UnmarshalStrict([]byte(raw), &spec)
	if err != nil || len(problems) != 0 || spec.Service != "secrets" || len(spec.Listeners) != 1 || len(spec.Access) != 1 {
		return SecretsPolicy{}, fmt.Errorf("unsupported secrets profile")
	}
	r := spec.Access[0]
	target := spec.Listeners[r.ListenerRef]
	if r.ListenerRef != "infisical-vault" || target.Namespace != "os-protected" || target.Service != "infisical-service" ||
		!maps.Equal(target.Selector, map[string]string{"app": "infisical"}) || target.Port != 8080 || target.Forwarding != "proxy" || !target.RequirePlatformMesh {
		return SecretsPolicy{}, fmt.Errorf("unexpected secrets receiver")
	}
	required := requirement{"ProviderGrant", "secret-settings-provider", "EachOperation"}
	if r.ID != "desktop-settings" || r.CallerRef != "desktop" || r.Scope != "PerTenant" || r.Binding != "VerifiedTenant" ||
		r.Hostname != "infisical-service.os-protected" || !maps.Equal(r.Query, map[string]string{"workspace": "settings"}) ||
		len(r.Require) != 1 || r.Require[0] != required {
		return SecretsPolicy{}, fmt.Errorf("unverified desktop secrets scope")
	}
	if len(r.Groups) == 0 || len(r.Groups) != len(spec.Groups) {
		return SecretsPolicy{}, fmt.Errorf("incomplete endpoint groups")
	}
	byURL := map[string]string{}
	for _, name := range r.Groups {
		g, ok := spec.Groups[name]
		if !ok || len(validation.IsDNS1123Label(name)) != 0 || g.Method != "POST" || g.PathType != "Exact" || len(g.Paths) == 0 {
			return SecretsPolicy{}, fmt.Errorf("unsupported secrets endpoint group")
		}
		for _, p := range g.Paths {
			url := p + "?workspace=settings"
			if !secretPath.MatchString(p) || byURL[url] != "" {
				return SecretsPolicy{}, fmt.Errorf("ambiguous secrets operation")
			}
			byURL[url] = p
		}
		delete(spec.Groups, name)
	}
	return SecretsPolicy{s.version, byURL}, nil
}

// DesktopBinding is supplied by the trusted enrollment and endpoint checks,
// never by a policy field or an HTTP header. Include both ends so a name
// reused after deletion cannot silently inherit a previous contribution.
type DesktopBinding struct {
	Tenant                               string
	User, Namespace, Account, Deployment types.UID
	TargetNamespace, Service, Receiver   types.UID
}

func (b DesktopBinding) valid() bool {
	return len(b.Tenant) <= 51 && len(validation.IsDNS1123Label(b.Tenant)) == 0 &&
		b.User != "" && b.Namespace != "" && b.Account != "" && b.Deployment != "" && b.TargetNamespace != "" && b.Service != "" && b.Receiver != ""
}

// ProviderGrant holds a private copy of one resolved Provider binding.
type ProviderGrant struct {
	binding DesktopBinding
	uid     types.UID
	rules   []rbac.PolicyRule
}

// DesktopProvider verifies the legacy Provider reference against an enrolled
// desktop. Its caller supplies the current trusted identity and live objects.
// A failed lookup must not be used to keep a previously cached permission.
func DesktopProvider(b DesktopBinding, role *rbac.ClusterRole, link *rbac.ClusterRoleBinding) (ProviderGrant, error) {
	name := b.Tenant + ":secret-settings-provider-svc"
	if !b.valid() || role == nil || link == nil || role.UID == "" || link.UID == "" ||
		role.DeletionTimestamp != nil || link.DeletionTimestamp != nil ||
		role.Name != name || link.Name != "backend:"+name ||
		role.Namespace != "" || link.Namespace != "" {
		return ProviderGrant{}, fmt.Errorf("unbound desktop provider")
	}
	subject := rbac.Subject{Kind: "ServiceAccount", Namespace: "user-space-" + b.Tenant, Name: "system-frontend"}
	ref := rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: name}
	if link.RoleRef != ref || !slices.Contains(link.Subjects, subject) ||
		role.Annotations["provider-registry-ref"] != "user-system-"+b.Tenant+"/secret" ||
		role.Annotations["provider-service-ref"] != "infisical-service.os-protected:8080" {
		return ProviderGrant{}, fmt.Errorf("unverified desktop provider scope")
	}
	return ProviderGrant{binding: b, uid: link.UID, rules: role.DeepCopy().Rules}, nil
}

// SecretsPlan contains evidence for one tenant and one receiver. An empty
// operations map contributes no transport. No authorization receipt is issued.
type SecretsPlan struct {
	version    Version
	binding    DesktopBinding
	operations map[string][]types.UID
}

func (p SecretsPlan) Version() Version        { return p.version }
func (p SecretsPlan) Binding() DesktopBinding { return p.binding }

func (p SecretsPlan) Paths() []string { return slices.Sorted(maps.Keys(p.operations)) }

func (p SecretsPlan) Sources(path string) []types.UID { return slices.Clone(p.operations[path]) }

// Preview intersects each operation independently with the verified grants.
// Stale and unrelated grants have no effect. Recompute from scratch on each
// pass, including after a restart or when only the bindings changed.
func (p SecretsPolicy) Preview(current DesktopBinding, grants []ProviderGrant) (SecretsPlan, error) {
	if !current.valid() || len(p.byURL) == 0 {
		return SecretsPlan{}, fmt.Errorf("missing verified desktop or policy")
	}
	plan := SecretsPlan{version: p.version, binding: current, operations: map[string][]types.UID{}}
	owners := map[types.UID]bool{}
	for _, grant := range grants {
		if grant.uid == "" {
			return SecretsPlan{}, fmt.Errorf("unresolved provider grant")
		}
		if grant.binding != current {
			continue
		}
		if owners[grant.uid] {
			return SecretsPlan{}, fmt.Errorf("ambiguous provider binding")
		}
		owners[grant.uid] = true
		for _, r := range grant.rules {
			if !slices.Contains(r.Verbs, "post") && !slices.Contains(r.Verbs, "*") {
				continue
			}
			for _, url := range r.NonResourceURLs {
				if path, ok := p.byURL[url]; ok {
					ids := plan.operations[path]
					if len(ids) == 0 || ids[len(ids)-1] != grant.uid {
						plan.operations[path] = append(ids, grant.uid)
					}
				}
			}
		}
	}
	for _, ids := range plan.operations {
		slices.Sort(ids)
	}
	return plan, nil
}

// Withdrawal separates losing one contribution from losing the last one.
// Removing the last Desktop transport contribution still requires checking
// all other sources and the actual policy union before deleting live objects.
type Withdrawal struct {
	Removed                map[string][]types.UID
	RemovedPaths           []string
	RemoveDesktopTransport bool
}

func (p SecretsPlan) WithdrawalTo(next SecretsPlan) (Withdrawal, error) {
	if !p.binding.valid() || !next.binding.valid() || p.binding.Tenant != next.binding.Tenant ||
		p.version.Installation != next.version.Installation || p.version.Root != next.version.Root ||
		next.version.Generation < p.version.Generation ||
		(p.version.Generation == next.version.Generation && p.version.Digest != next.version.Digest) {
		return Withdrawal{}, fmt.Errorf("unrelated or stale secrets plan")
	}
	change := Withdrawal{Removed: map[string][]types.UID{}}
	replaced := p.binding != next.binding
	for _, path := range p.Paths() {
		remaining := next.operations[path]
		if replaced || len(remaining) == 0 {
			change.RemovedPaths = append(change.RemovedPaths, path)
			remaining = nil
		}
		for _, id := range p.operations[path] {
			if _, found := slices.BinarySearch(remaining, id); !found {
				change.Removed[path] = append(change.Removed[path], id)
			}
		}
	}
	change.RemoveDesktopTransport = len(p.operations) > 0 && (replaced || len(next.operations) == 0)
	return change, nil
}
