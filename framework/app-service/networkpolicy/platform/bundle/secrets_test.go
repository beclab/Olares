package bundle

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	netv1 "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/json"
	"sigs.k8s.io/yaml"
)

const desktopProfile = `service: secrets
listeners:
  infisical-vault:
    namespace: os-protected
    service: infisical-service
    selector: {app: infisical}
    port: 8080
    forwarding: proxy
    requirePlatformMesh: true
endpointGroups:
  read:
    method: POST
    pathType: Exact
    paths: [/ListSecret, /RetrieveSecret]
  write:
    method: POST
    pathType: Exact
    paths: [/CreateSecret, /UpdateSecret, /DeleteSecret]
accessRules:
  - id: desktop-settings
    scope: PerTenant
    callerRef: desktop
    listenerRef: infisical-vault
    hostname: infisical-service.os-protected
    endpointGroups: [read, write]
    queryEquals: {workspace: settings}
    identityBinding: VerifiedTenant
    require:
      - type: ProviderGrant
        ref: secret-settings-provider
        match: EachOperation
`

func loadSecrets(t *testing.T, raw string) (Snapshot, error) {
	t.Helper()
	wire, err := yaml.YAMLToJSONStrict([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err = json.Unmarshal(wire, &spec); err != nil {
		t.Fatal(err)
	}
	m, s := fixture(t, spec)
	return Resolve(t.Context(), m, s)
}

func secrets(t *testing.T) SecretsPolicy {
	t.Helper()
	snap, err := loadSecrets(t, desktopProfile)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := snap.DesktopSecrets()
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

func TestRestrictedSecretsProfile(t *testing.T) {
	if _, err := (Snapshot{}).DesktopSecrets(); err == nil {
		t.Fatal("empty selection")
	}
	for _, edit := range [][2]string{
		{"port: 8080", "port: 4143"}, {"forwarding: proxy", "forwarding: native"}, {"app: infisical", "app: other"},
		{"VerifiedTenant", "RequestHeader"}, {"ProviderGrant", "Always"}, {"EachOperation", "Any"},
		{"POST", "GET"}, {"Exact", "PathPrefix"}, {"/ListSecret", "/"}, {"/ListSecret", "/CreateSecret"},
		{"[read, write]", "[read]"}, {"[read, write]", "[read, read]"}, {"[read, write]", "[read, missing]"},
		{"callerRef: desktop", "callerRef: wizard"}, {"workspace: settings", "workspace: other"},
		{"service: secrets", "service: secrets\nextra: true"}, {"scope: PerTenant", "Scope: PerTenant"},
		{"requirePlatformMesh: true", "requirePlatformMesh: false"}, {"infisical-service.os-protected", "other"},
	} {
		raw := strings.Replace(desktopProfile, edit[0], edit[1], 1)
		if raw == desktopProfile {
			t.Fatalf("invalid fixture %q", edit[0])
		}
		snap, err := loadSecrets(t, raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = snap.DesktopSecrets(); err == nil {
			t.Errorf("accepted %q", edit)
		}
	}
}

func identity(tenant string) DesktopBinding {
	return DesktopBinding{Tenant: tenant, User: types.UID("user-" + tenant), Namespace: types.UID("space-" + tenant),
		Account: types.UID("account-" + tenant), Deployment: types.UID("desktop-" + tenant),
		TargetNamespace: "protected", Service: "infisical-svc", Receiver: "infisical"}
}

func approved(b DesktopBinding, uid types.UID, paths ...string) ProviderGrant {
	var urls []string
	for _, p := range paths {
		urls = append(urls, p+"?workspace=settings")
	}
	return ProviderGrant{binding: b, uid: uid, rules: []rbac.PolicyRule{{Verbs: []string{"post"}, NonResourceURLs: urls}}}
}

func mustPreview(t *testing.T, p SecretsPolicy, b DesktopBinding, gs ...ProviderGrant) SecretsPlan {
	t.Helper()
	plan, err := p.Preview(b, gs)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Binding() != b || plan.Version() != p.version {
		t.Fatal("lost version or subject")
	}
	return plan
}

// Render through the existing generator and transport derivation. No candidate
// code is used to generate the expected grants or controller observations.
func existing(tenant string, paths []string) ([]unstructured.Unstructured, []netv1.NetworkPolicy) {
	server := unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "policy.linkerd.io/v1beta3", "kind": "Server", "metadata": map[string]any{"namespace": "os-protected", "name": "infisical-vault"},
		"spec": map[string]any{"port": int64(8080), "proxyProtocol": "HTTP/1", "accessPolicy": "deny", "podSelector": map[string]any{"matchLabels": map[string]any{"app": "infisical"}}},
	}}
	objects := frameworkmesh.DesktopSecretsGrant(tenant, func(path string) bool { return slices.Contains(paths, path) })
	if len(objects) > 0 {
		objects[0].SetGeneration(2)
		objects[0].Object["status"] = map[string]any{"parents": []any{map[string]any{
			"controllerName": "linkerd.io/policy-controller", "parentRef": map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "infisical-vault"},
			"conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}},
		}}}
	}
	objects = append(objects, server)
	return objects, catalog.MeshPolicies("os-protected", objects)
}

func providerObjects(g ProviderGrant) (*rbac.ClusterRole, *rbac.ClusterRoleBinding) {
	tenant := g.binding.Tenant
	name := tenant + ":secret-settings-provider-svc"
	role := &rbac.ClusterRole{}
	role.UID, role.Name, role.Rules = "role", name, g.rules
	role.Annotations = map[string]string{
		"provider-registry-ref": "user-system-" + tenant + "/secret",
		"provider-service-ref":  "infisical-service.os-protected:8080",
	}
	link := &rbac.ClusterRoleBinding{}
	link.UID, link.Name = g.uid, "backend:"+name
	link.RoleRef = rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: name}
	link.Subjects = []rbac.Subject{{Kind: "ServiceAccount", Namespace: "user-space-" + tenant, Name: "system-frontend"}}
	return role, link
}

func TestProviderEnrollment(t *testing.T) {
	b := identity("alice")
	p := secrets(t)
	for _, reason := range []string{"registry", "target", "binding", "subject", "ref", "uid", "missing", "copy"} {
		role, link := providerObjects(approved(b, "grant", "/ListSecret"))
		switch reason {
		case "registry":
			role.Annotations["provider-registry-ref"] = "user-system-bob/secret"
		case "target":
			role.Annotations["provider-service-ref"] = "other"
		case "binding":
			link.Name = "other"
		case "subject":
			link.Subjects[0].Namespace = "user-space-bob"
		case "ref":
			link.RoleRef.Name = "other"
		case "uid":
			link.UID = ""
		case "missing":
			role = nil
		}
		g, err := DesktopProvider(b, role, link)
		if reason == "copy" {
			if err != nil {
				t.Fatal(err)
			}
			role.Rules[0].NonResourceURLs[0] = "/DeleteSecret?workspace=settings"
			if !slices.Equal(mustPreview(t, p, b, g).Paths(), []string{"/ListSecret"}) {
				t.Fatal("provider changed after validation")
			}
			continue
		}
		if err == nil {
			t.Fatalf("unverified grant: %s", reason)
		}
		if _, err := p.Preview(b, []ProviderGrant{g}); err == nil {
			t.Fatal("unresolved grant accepted")
		}
	}
}

func TestAllDesktopSecretsSubsets(t *testing.T) {
	p := secrets(t)
	paths := []string{"/CreateSecret", "/DeleteSecret", "/ListSecret", "/RetrieveSecret", "/UpdateSecret"}
	for _, tenant := range []string{"alice", "bob"} {
		for mask := 0; mask < 32; mask++ {
			t.Run(fmt.Sprintf("%s/%02d", tenant, mask), func(t *testing.T) {
				var want []string
				for bit, path := range paths {
					if mask&(1<<bit) != 0 {
						want = append(want, path)
					}
				}
				b := identity(tenant)
				grant := approved(b, "grant", want...)
				if mask%2 == 0 {
					grant.rules[0].Verbs = []string{"*"}
				}
				grant.rules = append(grant.rules, grant.rules[0], rbac.PolicyRule{Verbs: []string{"post"}, NonResourceURLs: []string{"/*", "/ListSecret?workspace=dashboard", "/ListSecret?workspace=settings&workspace=dashboard"}}, rbac.PolicyRule{Verbs: []string{"get"}, NonResourceURLs: []string{"/RetrieveSecret?workspace=settings"}})
				role, link := providerObjects(grant)
				resolved, err := DesktopProvider(b, role, link)
				if err != nil {
					t.Fatal(err)
				}
				plan := mustPreview(t, p, b, resolved, approved(identity("other"), "other", paths...))
				if !slices.Equal(plan.Paths(), want) {
					t.Fatalf("got %v, want %v", plan.Paths(), want)
				}
				for _, path := range want {
					if !slices.Equal(plan.Sources(path), []types.UID{"grant"}) {
						t.Fatal("wrong sources")
					}
				}
				if err := plan.CompareDesktop(existing(tenant, want)); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestSecretsProjectionRejectsDrift(t *testing.T) {
	p := secrets(t)
	b := identity("alice")
	want := []string{"/ListSecret", "/DeleteSecret"}
	plan := mustPreview(t, p, b, approved(b, "approved", want...))
	for _, test := range []string{"other", "duplicate", "unknown", "stale", "server", "role", "host", "tenant", "verb", "workspace", "repeat", "direct", "missing", "extra", "peer", "path"} {
		t.Run(test, func(t *testing.T) {
			mesh, np := existing("alice", want)
			s := mesh[0].Object["spec"].(map[string]any)
			r := s["rules"].([]any)[0].(map[string]any)
			ms := r["matches"].([]any)
			m := ms[0].(map[string]any)
			switch test {
			case "other":
				mesh, np = existing("bob", want)
			case "duplicate":
				mesh = append(mesh, mesh[0])
			case "unknown":
				mesh[0].SetKind("Other")
			case "stale":
				mesh[0].SetGeneration(3)
			case "server":
				mesh[3].Object["spec"].(map[string]any)["accessPolicy"] = "audit"
			case "role":
				delete(mesh[2].Object, "spec")
			case "host":
				delete(s, "hostnames")
			case "tenant":
				delete(r, "filters")
			case "verb":
				m["method"] = "GET"
			case "workspace":
				delete(m, "queryParams")
			case "repeat":
				ms[1] = ms[0]
			case "direct":
				np[0].Spec.Ingress[0].Ports[0].Port.IntVal = 8080
			case "missing":
				np = nil
			case "extra":
				np = append(np, np[0])
			case "peer":
				np[0].Spec.Ingress[0].From[0].NamespaceSelector = nil
			case "path":
				mesh, np = existing("alice", []string{"/ListSecret", "/CreateSecret"})
			}
			if err := plan.CompareDesktop(mesh, np); err == nil {
				t.Fatal("accepted drift")
			}
		})
	}
	if err := mustPreview(t, p, b).CompareDesktop(existing("alice", want)); err == nil {
		t.Fatal("accepted residual permissions")
	}
	if err := (SecretsPlan{}).CompareDesktop(nil, nil); err == nil {
		t.Fatal("uninitialized plan matched")
	}
}

func TestSharedDesktopWithdrawal(t *testing.T) {
	p := secrets(t)
	b := identity("alice")
	a := approved(b, "a", "/ListSecret")
	other := approved(b, "b", "/ListSecret")
	write := approved(b, "c", "/CreateSecret")
	first := mustPreview(t, p, b, write, other, a)
	got := first.Sources("/ListSecret")
	if !slices.Equal(got, []types.UID{"a", "b"}) {
		t.Fatal(got)
	}
	got[0] = "changed"
	second := mustPreview(t, secrets(t), b, other, write)
	third := mustPreview(t, secrets(t), b, write)
	fourth := mustPreview(t, secrets(t), b)
	for _, tc := range []struct {
		old, next             SecretsPlan
		path                  string
		id                    types.UID
		losePath, loseChannel bool
	}{
		{first, second, "/ListSecret", "a", false, false},
		{second, third, "/ListSecret", "b", true, false},
		{third, fourth, "/CreateSecret", "c", true, true},
	} {
		diff, err := tc.old.WithdrawalTo(tc.next)
		if err != nil || len(diff.Removed) != 1 || !slices.Equal(diff.Removed[tc.path], []types.UID{tc.id}) ||
			slices.Contains(diff.RemovedPaths, tc.path) != tc.losePath || diff.RemoveDesktopTransport != tc.loseChannel {
			t.Fatalf("unexpected withdrawal %+v: %v", diff, err)
		}
	}
}

func TestNarrowSelectedSecretsVersion(t *testing.T) {
	b := identity("alice")
	g := approved(b, "provider", "/ListSecret", "/RetrieveSecret")
	before := mustPreview(t, secrets(t), b, g)
	data, err := yaml.YAMLToJSONStrict([]byte(strings.Replace(desktopProfile, "/ListSecret, /RetrieveSecret", "/ListSecret", 1)))
	if err != nil {
		t.Fatal(err)
	}
	var narrowed map[string]any
	if err := json.Unmarshal(data, &narrowed); err != nil {
		t.Fatal(err)
	}
	m, selection := fixture(t, narrowed)
	// A replacement is published with a new name and UID, never in place.
	next := m.services["secrets-v1"]
	next.SetName("secrets-v2")
	next.SetUID("second")
	delete(m.services, "secrets-v1")
	m.services["secrets-v2"] = next
	ref := references(m)[0].(map[string]any)
	ref["name"], ref["uid"] = "secrets-v2", "second"
	m.root.SetGeneration(2)
	selection.Version.Generation = 2
	selection.Version.Digest, err = RootDigest(rootSpec(m))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := Resolve(t.Context(), m, selection)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := snapshot.DesktopSecrets()
	if err != nil {
		t.Fatal(err)
	}
	after := mustPreview(t, policy, b, g)
	diff, err := before.WithdrawalTo(after)
	if err != nil || diff.RemoveDesktopTransport || !slices.Equal(diff.RemovedPaths, []string{"/RetrieveSecret"}) {
		t.Fatalf("unexpected effect of narrowing: %+v, %v", diff, err)
	}
	if err := after.CompareDesktop(existing("alice", before.Paths())); err == nil {
		t.Fatal("old authorization still accepted")
	}
	if err := after.CompareDesktop(existing("alice", []string{"/ListSecret"})); err != nil {
		t.Fatal(err)
	}
	if _, err := after.WithdrawalTo(before); err == nil {
		t.Fatal("older plan superseded the selected generation")
	}
}

func TestBindingAndVersionIsolation(t *testing.T) {
	p := secrets(t)
	b := identity("alice")
	grant := approved(b, "a", "/ListSecret")
	before := mustPreview(t, p, b, grant)
	if _, err := p.Preview(DesktopBinding{}, nil); err == nil {
		t.Fatal("missing verified identity")
	}
	if _, err := p.Preview(b, []ProviderGrant{grant, grant}); err == nil {
		t.Fatal("duplicate ownership")
	}
	changed := b
	changed.Account = "new"
	after := mustPreview(t, p, changed, grant)
	if len(after.Paths()) != 0 {
		t.Fatal("replacement inherited access")
	}
	diff, err := before.WithdrawalTo(after)
	if err != nil || !diff.RemoveDesktopTransport {
		t.Fatal("old contribution not removed")
	}
	for _, reason := range []string{"tenant", "empty", "previous", "mixed", "root", "install"} {
		next := before
		switch reason {
		case "tenant":
			next = mustPreview(t, p, identity("bob"))
		case "empty":
			next = SecretsPlan{}
		case "previous":
			next.version.Generation--
		case "mixed":
			next.version.Digest = "other"
		case "root":
			next.version.Root = "replacement"
		case "install":
			next.version.Installation = "other"
		}
		if _, err := before.WithdrawalTo(next); err == nil {
			t.Fatalf("accepted %s", reason)
		}
	}
}
