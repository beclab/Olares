package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	admission "k8s.io/api/admission/v1"
	reg "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	builtinKey   = Group + "/builtin-grants"
	setKind      = "AppCapabilitySet"
	policyKind   = "AppAccessPolicy"
	grantReceipt = "traffic-policy-status"
	releaseName  = "traffic-policy-controller"
	installation = Group + "/network-installation"
)

// The protected network receipt contains an index, never a second copy of
// the rules. Historical UIDs stay pinned even after Helm drops a declaration.
type grantEntry struct {
	Schema          int       `json:"schema,omitempty"`
	DaemonNamespace string    `json:"daemonNamespace,omitempty"`
	Receivers       string    `json:"receivers,omitempty"`
	Hash            string    `json:"hash"`
	Core            bool      `json:"core"`
	Legacy          types.UID `json:"legacy,omitempty"`
}

type grantIndex map[string]grantEntry

func hashJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func helmOwner(o metav1.Object) bool {
	return o.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" &&
		o.GetAnnotations()["meta.helm.sh/release-name"] == releaseName &&
		o.GetAnnotations()["meta.helm.sh/release-namespace"] == Namespace
}

func releaseIndex(cm *core.ConfigMap, uid types.UID, revision string) (grantIndex, error) {
	var index grantIndex
	if uid == "" || cm.Namespace != Namespace || cm.Name != grantReceipt || cm.DeletionTimestamp != nil || !helmOwner(cm) ||
		cm.Annotations[installation] != string(uid) || cm.Annotations["revision"] == "" ||
		revision != "" && revision != cm.Annotations["revision"] ||
		json.Unmarshal([]byte(cm.Annotations[Group+"/grant-index"]), &index) != nil {
		return nil, fmt.Errorf("invalid Helm access receipt")
	}
	coreSet, corePolicy := false, false
	for key, e := range index {
		kind, name, _ := strings.Cut(key, "/")
		if (kind != setKind && kind != policyKind) || len(validation.IsDNS1123Subdomain(name)) > 0 || len(e.Hash) != 64 || strings.Trim(e.Hash, "0123456789abcdef") != "" {
			return nil, fmt.Errorf("invalid grant index key %q", key)
		}
		if e.Schema != 0 && e.Schema != 2 || e.Receivers != "" && (!e.Core || kind != setKind) || e.DaemonNamespace != "" && e.DaemonNamespace != "os-framework" && e.DaemonNamespace != "os-protected" {
			return nil, fmt.Errorf("invalid scope for %s", key)
		}
		if e.Core {
			coreSet = coreSet || kind == setKind
			corePolicy = corePolicy || kind == policyKind
		}
	}
	if !coreSet || !corePolicy {
		return nil, fmt.Errorf("missing core access declarations")
	}
	return index, nil
}

func grantKey(o *unstructured.Unstructured) string { return o.GetKind() + "/" + o.GetName() }

func (e grantEntry) matches(o *unstructured.Unstructured, uid types.UID) bool {
	if o == nil || e.Hash == "" || o.GetNamespace() != Namespace || o.GetAPIVersion() != Group+"/"+Version || o.GetDeletionTimestamp() != nil ||
		len(o.GetOwnerReferences()) != 0 || len(o.GetFinalizers()) != 0 || hashJSON(defaultedSpec(o)) != e.Hash {
		return false
	}
	if e.Schema == 2 {
		var daemon string
		switch o.GetKind() {
		case setKind:
			t, err := Target(o)
			if err != nil || t.Workload == nil {
				return false
			}
			if t.Workload.Kind == "DaemonSet" {
				daemon = t.Namespace
			}
		case policyKind:
			s, err := SystemSource(o)
			if err != nil || s.NamespaceType == "Platform" && s.Workload == nil {
				return false
			}
			if s.Workload != nil && s.Workload.Kind == "DaemonSet" {
				daemon = s.Namespace
			}
		default:
			return false
		}
		if daemon != e.DaemonNamespace {
			return false
		}
	}
	if e.Legacy != "" {
		return o.GetUID() == e.Legacy
	}
	return uid != "" && helmOwner(o) && o.GetAnnotations()[installation] == string(uid) && o.GetAnnotations()["helm.sh/resource-policy"] == "keep"
}

// Helm may submit policies before their sets or workloads exist. This only
// accepts declarations bound to the current release receipt. Bind and status admission verify live identities.
func (a Authority) admitDeclaration(ctx context.Context, r Registry, req admission.AdmissionRequest, o *unstructured.Unstructured) bool {
	if req.Namespace != Namespace || req.Resource.Version != Version || req.SubResource != "" || req.UserInfo.Username == "" {
		return false
	}
	switch req.Resource.Resource {
	case "appcapabilitysets":
		if o.GetKind() != setKind {
			return false
		}
	case "appaccesspolicies":
		if o.GetKind() != policyKind || stringAt(o, "spec", "system", "targetRef") == "" ||
			stringAt(o, "spec", "requestRef") != "" || stringAt(o, "spec", "desiredState") != "Active" {
			return false
		}
	default:
		return false
	}
	switch req.Operation {
	case admission.Create:
		if _, ok := o.Object["status"]; ok {
			return false
		}
	case admission.Update:
		old := new(unstructured.Unstructured)
		if old.UnmarshalJSON(req.OldObject.Raw) != nil || !sameObject(o, old, o.GetKind()) || a.Replaced(o) ||
			!helmOwner(old) || old.GetAnnotations()[installation] != string(a.installation) || !reflect.DeepEqual(o.Object["status"], old.Object["status"]) ||
			(!SameSpec(o, old) && (a.inventory.pin(old) != old.GetUID() || !canRevise(old, o))) {
			return false
		}
	default:
		return false
	}
	cm, err := r.Client.CoreV1().ConfigMaps(Namespace).Get(ctx, grantReceipt, metav1.GetOptions{})
	if err != nil || cm.Annotations[Group+"/grant-installer"] != req.UserInfo.Username+"|"+req.UserInfo.UID {
		return false
	}
	index, err := releaseIndex(cm, a.installation, "")
	e := index[grantKey(o)]
	return err == nil && (req.Operation != admission.Create || e.Schema == 2) && e.Legacy == "" && e.matches(o, a.installation)
}

// Only the admission registration owner records object UIDs. Keep pins across
// upgrades, including revoked policies. The executor cannot replace the record.
type builtinInventory struct {
	Active   grantIndex           `json:"active,omitempty"`
	Digest   string               `json:"digest"`
	Revision string               `json:"revision,omitempty"`
	Sets     map[string]types.UID `json:"sets"`
	Policies map[string]types.UID `json:"policies"`
}

func newInventory() builtinInventory {
	return builtinInventory{Sets: map[string]types.UID{}, Policies: map[string]types.UID{}}
}

func readInventory(raw string) (builtinInventory, error) {
	var i builtinInventory
	if raw == "" {
		return newInventory(), nil
	}
	if json.Unmarshal([]byte(raw), &i) != nil || i.Digest == "" || i.Sets == nil || i.Policies == nil {
		return i, fmt.Errorf("invalid system grant inventory")
	}
	for _, ids := range []map[string]types.UID{i.Sets, i.Policies} {
		for name, id := range ids {
			if name == "" || id == "" {
				return i, fmt.Errorf("invalid system grant identity")
			}
		}
	}
	return i, nil
}

func (i builtinInventory) objects(c Catalog, kind string) (map[string]*unstructured.Unstructured, map[string]types.UID) {
	if kind == policyKind {
		return c.Policies, i.Policies
	}
	return c.Sets, i.Sets
}

func (i builtinInventory) pin(obj *unstructured.Unstructured) types.UID {
	switch obj.GetKind() {
	case setKind:
		return i.Sets[obj.GetName()]
	case policyKind:
		return i.Policies[obj.GetName()]
	}
	return ""
}

// Replaced reports a UID change for a previously observed system object.
// Unrelated application requests never share this inventory.
func (a Authority) Replaced(obj *unstructured.Unstructured) bool {
	id := a.inventory.pin(obj)
	return id != "" && obj.GetUID() != id
}

func (a Authority) inactive(o *unstructured.Unstructured) bool {
	if o == nil {
		return false
	}
	if a.inventory.pin(o) == "" {
		return helmOwner(o) || o.GetAnnotations()[installation] != ""
	}
	return a.Replaced(o) || !a.inventory.Active[grantKey(o)].matches(o, a.installation)
}

func (a Authority) RetiredBuiltin(set, policy *unstructured.Unstructured) bool {
	return a.inactive(set) || a.inactive(policy)
}

func (r Registry) grantIndex(ctx context.Context, uid types.UID, revision string) (grantIndex, error) {
	cm, err := r.Client.CoreV1().ConfigMaps(Namespace).Get(ctx, grantReceipt, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return releaseIndex(cm, uid, revision)
}

// BootstrapGrants runs before the first webhook registration. Only the
// exact, unpublished Helm declarations can predate admission. Pin their
// UIDs in the initial guard without granting any authority yet.
func (r Registry) BootstrapGrants(ctx context.Context, uid types.UID, annotations map[string]string) error {
	c, err := r.Catalog(ctx)
	if err != nil {
		return err
	}
	if len(c.Requests) != 0 {
		return fmt.Errorf("access requests predate admission")
	}
	if len(c.Sets)+len(c.Policies) == 0 {
		return nil
	}
	index, err := r.grantIndex(ctx, uid, "")
	if err != nil {
		return err
	}
	if len(index) != len(c.Sets)+len(c.Policies) {
		return fmt.Errorf("unexpected access resources before admission")
	}
	i := newInventory()
	i.Digest = hashJSON(index)
	for key, e := range index {
		kind, name, _ := strings.Cut(key, "/")
		live, pins := i.objects(c, kind)
		o := live[name]
		if e.Schema != 2 || e.Legacy != "" || !Current(o, kind) || o.Object["status"] != nil || !e.matches(o, uid) {
			return fmt.Errorf("unverified pre-admission grant %s", key)
		}
		pins[name] = o.GetUID()
	}
	raw, err := json.Marshal(i)
	if err != nil {
		return err
	}
	annotations[builtinKey] = string(raw)
	return nil
}

// Observe the entire release independently of the executor. A revision is a
// receipt for exact immutable specs, not evidence of any tenant's readiness.
func (r Registry) RecordBuiltins(ctx context.Context, uid types.UID, revision string) error {
	a, scope, err := r.Platform(ctx, uid)
	if err != nil {
		return err
	}
	configs := r.Client.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	g, err := configs.Get(ctx, GuardName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if err = a.checkGuard(g, uid, scope); err != nil {
		return err
	}

	index, err := r.grantIndex(ctx, uid, revision)
	if err != nil {
		return err
	}
	i, err := readInventory(g.Annotations[builtinKey])
	if err != nil {
		return err
	}
	c, err := r.systemCatalog(ctx)
	if err != nil {
		return err
	}
	i.Digest, i.Revision, i.Active = hashJSON(index), revision, grantIndex{}
	for key, e := range index {
		kind, name, _ := strings.Cut(key, "/")
		live, pins := i.objects(c, kind)
		o := live[name]
		if e.Schema == 0 && pins[name] == "" || !Current(o, kind) || pins[name] != "" && pins[name] != o.GetUID() || e.Legacy != "" && e.Legacy != pins[name] {
			if e.Core {
				i.Revision = ""
			}
			continue
		}
		revoked := kind == policyKind && stringAt(o, "spec", "desiredState") == "Revoked"
		if revoked {
			o = o.DeepCopy()
			if err := unstructured.SetNestedField(o.Object, "Active", "spec", "desiredState"); err != nil {
				return err
			}
		}
		if !e.matches(o, uid) {
			if e.Core {
				i.Revision = ""
			}
			continue
		}
		pins[name] = o.GetUID()
		if !revoked {
			i.Active[key] = e
		} else if e.Core {
			i.Revision = ""
		}
	}
	for name, p := range c.Policies {
		key := policyKind + "/" + name
		e, ok := i.Active[key]
		if !ok {
			continue
		}
		ref := stringAt(p, "spec", "system", "targetRef")
		target, ok := i.Active[setKind+"/"+ref]
		if ok && (!e.Core || target.Core) && stringAt(p, "spec", "desiredState") == "Active" && stringAt(p, "spec", "requestRef") == "" {
			if _, err := systemMatches(c.Sets[ref], p); err == nil {
				continue
			}
		}
		delete(i.Active, key)
		if e.Core {
			i.Revision = ""
		}
	}
	raw, err := json.Marshal(i)
	if err != nil || string(raw) == g.Annotations[builtinKey] {
		return err
	}
	g.Annotations[builtinKey] = string(raw)
	_, err = configs.Update(ctx, g, metav1.UpdateOptions{})
	return err
}

// Only core declarations participate in the installation handoff. Components
// can ship before their own services are ready without blocking activation.
func (a Authority) BuiltinPolicies(ctx context.Context, r Registry, revision string) (Catalog, error) {
	index, err := r.grantIndex(ctx, a.installation, revision)
	if err != nil || revision == "" || a.withdrawOnly || a.inventory.Revision != revision || a.inventory.Digest != hashJSON(index) {
		return Catalog{}, fmt.Errorf("waiting for system grant registration")
	}
	c, err := r.systemCatalog(ctx)
	if err != nil {
		return Catalog{}, err
	}
	out := Catalog{Sets: map[string]*unstructured.Unstructured{}, Policies: map[string]*unstructured.Unstructured{}}
	for key, e := range index {
		if !e.Core {
			continue
		}
		kind, name, _ := strings.Cut(key, "/")
		live, result := c.Sets, out.Sets
		if kind == policyKind {
			live, result = c.Policies, out.Policies
		}
		o := live[name]
		if !Current(o, kind) || !Published(o) || a.inventory.pin(o) != o.GetUID() || a.inventory.Active[key] != e || !e.matches(o, a.installation) {
			return Catalog{}, fmt.Errorf("unavailable system grant %s", key)
		}
		result[name] = o
	}
	return out, nil
}

// Derive both RBAC and watches from verified active declarations.
func (a Authority) DaemonNamespaces() map[string]bool {
	out := map[string]bool{}
	for key, e := range a.inventory.Active {
		ns := e.DaemonNamespace
		if e.Schema == 0 && key == setKind+"/files-internal-v1" {
			ns = "os-framework"
		}
		if ns != "" && a.Fences[ns].Mesh && a.Fences[ns].UID != "" {
			out[ns] = true
		}
	}
	return out
}

type RequiredReceiver struct {
	TargetSpec
	Phases []string `json:"phases"`
}

func (a Authority) RequiredReceivers(phase string) ([]RequiredReceiver, error) {
	var out []RequiredReceiver
	for key, e := range a.inventory.Active {
		if e.Receivers == "" {
			continue
		}
		var receivers []RequiredReceiver
		if json.Unmarshal([]byte(e.Receivers), &receivers) != nil || len(receivers) == 0 {
			return nil, fmt.Errorf("invalid receivers for %s", key)
		}
		for _, r := range receivers {
			fence := a.Fences[r.Namespace]
			if !fence.Mesh || fence.UID == "" || r.Workload == nil || !r.Workload.Static() ||
				r.Account == "" || r.Account == "default" || r.PortName == "" || r.Service == "" ||
				r.Port < 1 || r.Port > 65535 || !validPort(r.TargetPort) || len(r.Phases) == 0 ||
				slices.ContainsFunc(r.Phases, func(p string) bool { return p != "install" && p != "upgrade" }) {
				return nil, fmt.Errorf("unverified receiver for %s", key)
			}
			if slices.Contains(r.Phases, phase) {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

var releaseSuffix = regexp.MustCompile("-v[1-9][0-9]*$")

// The active release must select one version. Never pick the newest by name.
func (index grantIndex) policy(base string) (string, error) {
	name := ""
	for key, e := range index {
		candidate, policy := strings.CutPrefix(key, policyKind+"/")
		if !policy || !e.Core || candidate != base && releaseSuffix.ReplaceAllString(candidate, "") != base {
			continue
		}
		if name != "" {
			return "", fmt.Errorf("ambiguous active policy %s", base)
		}
		name = candidate
	}
	if name == "" {
		return "", fmt.Errorf("no active policy %s", base)
	}
	return name, nil
}

// ReadActiveRelease binds an operation to the registration owner's version,
// exact Helm specs and UIDs, including revocations during an upgrade.
func ReadActiveRelease(ctx context.Context, c client.Reader, uid types.UID, base string) (SystemRelease, error) {
	var guard reg.ValidatingWebhookConfiguration
	if err := c.Get(ctx, client.ObjectKey{Name: GuardName}, &guard); err != nil {
		return SystemRelease{}, err
	}
	if uid == "" || guard.DeletionTimestamp != nil || guard.Annotations[InstallationKey] != string(uid) {
		return SystemRelease{}, fmt.Errorf("invalid access guard")
	}
	i, err := readInventory(guard.Annotations[builtinKey])
	if err != nil {
		return SystemRelease{}, err
	}
	r, err := i.Active.read(ctx, c, uid, base)
	if err != nil {
		return SystemRelease{}, err
	}
	if i.pin(r.Set) != r.Set.GetUID() || i.pin(r.Policy) != r.Policy.GetUID() {
		return SystemRelease{}, fmt.Errorf("replaced system release")
	}
	return r, nil
}

// ReadGatewayRelease verifies both live specs against the installer's index
// before any route is compiled from their HTTP matches.
func ReadGatewayRelease(ctx context.Context, c client.Reader, uid types.UID, name string) (SystemRelease, error) {
	var cm core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: grantReceipt}, &cm); err != nil {
		return SystemRelease{}, err
	}
	index, err := releaseIndex(&cm, uid, "")
	if err != nil {
		return SystemRelease{}, err
	}
	release, err := index.read(ctx, c, uid, name)
	if err != nil {
		return SystemRelease{}, err
	}
	source, err := SystemSource(release.Policy)
	if err != nil || source.Namespace != "os-gateway" || source.Application != "app-gateway" || source.Account != "app-gateway-proxy" {
		return SystemRelease{}, fmt.Errorf("unexpected Gateway caller for %s", name)
	}
	return release, nil
}

func (index grantIndex) read(ctx context.Context, c client.Reader, uid types.UID, base string) (SystemRelease, error) {
	name, err := index.policy(base)
	if err != nil {
		return SystemRelease{}, err
	}
	read := func(kind, name string) (*unstructured.Unstructured, error) {
		e := index[kind+"/"+name]
		if !e.Core {
			return nil, fmt.Errorf("unknown core grant %s", name)
		}
		o := new(unstructured.Unstructured)
		o.SetAPIVersion(Group + "/" + Version)
		o.SetKind(kind)
		if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name}, o); err != nil {
			return nil, err
		}
		if !Current(o, kind) || !e.matches(o, uid) {
			return nil, fmt.Errorf("unexpected core grant %s", name)
		}
		return o, nil
	}
	p, err := read(policyKind, name)
	if err != nil {
		return SystemRelease{}, err
	}
	if stringAt(p, "spec", "desiredState") != "Active" {
		return SystemRelease{}, fmt.Errorf("inactive system policy %s", name)
	}
	s, err := read(setKind, stringAt(p, "spec", "system", "targetRef"))
	if err != nil {
		return SystemRelease{}, err
	}
	if _, err = systemMatches(s, p); err != nil {
		return SystemRelease{}, err
	}
	return SystemRelease{Set: s, Policy: p}, nil
}
