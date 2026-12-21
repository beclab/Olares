package access

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	builtinKey = Group + "/builtin-grants"
	setKind    = "AppCapabilitySet"
	policyKind = "AppAccessPolicy"
)

type declarations struct {
	sets, policies map[string]*unstructured.Unstructured
	digest         string
}

// The read-only volume is mounted under its release digest. The expected
// digest comes from the Pod spec, never from the ConfigMap being verified.
var builtins = sync.OnceValues(func() (declarations, error) {
	return mountedBuiltins(os.DirFS("/etc/olares/access"))
})

func mountedBuiltins(root fs.FS) (declarations, error) {
	entries, err := fs.ReadDir(root, ".")
	if err != nil {
		return declarations{}, fmt.Errorf("read access catalog mount: %w", err)
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		return declarations{}, fmt.Errorf("expected one access catalog mount")
	}
	pin := entries[0].Name()
	files, err := fs.Sub(root, pin)
	if err != nil {
		return declarations{}, err
	}
	return verifiedBuiltins(files, pin)
}

// ValidateBuiltins fails startup before either writer uses a partial release.
func ValidateBuiltins() error {
	_, err := builtins()
	return err
}

func verifiedBuiltins(files fs.FS, expected string) (declarations, error) {
	if len(expected) != sha256.Size*2 {
		return declarations{}, fmt.Errorf("missing access rule digest")
	}
	return decodeBuiltins(files, expected)
}

func decodeBuiltins(files fs.FS, expected string) (declarations, error) {
	// Hash exactly the bytes decoded below, including file names. The
	// second digest is over defaulted CR specs for the UID-pinned inventory.
	dataByName := map[string]string{}
	d := declarations{sets: map[string]*unstructured.Unstructured{}, policies: map[string]*unstructured.Unstructured{}}
	paths, err := fs.Glob(files, "builtin/*.yaml")
	if err != nil {
		return d, err
	}
	for _, path := range paths {
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return d, err
		}
		dataByName[path[len("builtin/"):]] = string(data)
		dec := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
		for {
			obj := new(unstructured.Unstructured)
			if err := dec.Decode(obj); err == io.EOF {
				break
			} else if err != nil {
				return d, fmt.Errorf("decode %s: %w", path, err)
			}
			dst := d.sets
			if obj.GetKind() == policyKind {
				dst = d.policies
			} else if obj.GetKind() != setKind {
				return d, fmt.Errorf("unexpected kind in %s", path)
			}
			if obj.GetAPIVersion() != Group+"/"+Version || obj.GetNamespace() != Namespace || obj.GetName() == "" || dst[obj.GetName()] != nil {
				return d, fmt.Errorf("invalid or duplicate system grant in %s", path)
			}
			dst[obj.GetName()] = obj
		}
	}
	{
		raw, err := json.Marshal(dataByName)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != expected {
			return declarations{}, fmt.Errorf("access rule catalog digest mismatch")
		}
	}
	if len(d.policies) == 0 {
		return d, fmt.Errorf("empty system grants")
	}
	used := map[string]bool{}
	for name, p := range d.policies {
		ref := stringAt(p, "spec", "system", "targetRef")
		if d.sets[ref] == nil || stringAt(p, "spec", "desiredState") != "Active" || stringAt(p, "spec", "requestRef") != "" {
			return d, fmt.Errorf("invalid system policy %s", name)
		}
		if _, err := systemMatches(d.sets[ref], p); err != nil {
			return d, fmt.Errorf("invalid system policy %s: %w", name, err)
		}
		used[ref] = true
	}
	if len(used) != len(d.sets) {
		return d, fmt.Errorf("unused system capability set")
	}
	specs := map[string]any{}
	for name, obj := range d.sets {
		specs[setKind+"/"+name] = defaultedSpec(obj)
	}
	for name, obj := range d.policies {
		specs[policyKind+"/"+name] = obj.Object["spec"]
	}
	raw, err := json.Marshal(specs)
	d.digest = fmt.Sprintf("%x", sha256.Sum256(raw))
	return d, err
}

// GatewayRelease returns an isolated copy of the reviewed CRs. The route
// writer never takes an HTTP match or a backend from a mutable live spec.
func GatewayRelease(name string) (SystemRelease, error) {
	d, err := builtins()
	if err != nil {
		return SystemRelease{}, err
	}
	p := d.policies[name]
	if p == nil || stringAt(p, "spec", "system", "source", "namespace") != "os-gateway" ||
		stringAt(p, "spec", "system", "source", "application") != "app-gateway" ||
		stringAt(p, "spec", "system", "source", "serviceAccount") != "app-gateway-proxy" {
		return SystemRelease{}, fmt.Errorf("unknown Gateway grant %s", name)
	}
	return SystemRelease{Set: d.sets[stringAt(p, "spec", "system", "targetRef")].DeepCopy(), Policy: p.DeepCopy()}, nil
}

func matchesBuiltin(obj *unstructured.Unstructured) bool {
	d, err := builtins()
	if err != nil || obj == nil || obj.GetNamespace() != Namespace || obj.GetAPIVersion() != Group+"/"+Version ||
		obj.GetDeletionTimestamp() != nil || len(obj.GetOwnerReferences()) != 0 || len(obj.GetFinalizers()) != 0 {
		return false
	}
	if obj.GetKind() == setKind {
		return SameSpec(d.sets[obj.GetName()], obj)
	}
	return obj.GetKind() == policyKind && SameSpec(d.policies[obj.GetName()], obj)
}

// Only the admission registration owner records object UIDs. Keep pins across
// upgrades, including revoked policies. The executor cannot replace the record.
type builtinInventory struct {
	Digest   string               `json:"digest"`
	Revision string               `json:"revision,omitempty"`
	Sets     map[string]types.UID `json:"sets"`
	Policies map[string]types.UID `json:"policies"`
}

func readInventory(raw string) (builtinInventory, error) {
	var i builtinInventory
	if raw == "" {
		i.Sets, i.Policies = map[string]types.UID{}, map[string]types.UID{}
		return i, nil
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

// Retain immutable published CRs and their UID pins for safe rollback and
// withdrawal. Only the currently installed catalog can contribute callers
// for a pinned system policy. Independent administrative grants are separate.
func (a Authority) RetiredBuiltin(set, policy *unstructured.Unstructured) bool {
	if policy == nil || a.inventory.Policies[policy.GetName()] == "" {
		return false
	}
	return !matchesBuiltin(policy) || !matchesBuiltin(set)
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
	d, err := builtins()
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
	i.Digest, i.Revision = d.digest, revision
	for _, group := range []struct {
		want, live map[string]*unstructured.Unstructured
		pins       map[string]types.UID
	}{{d.sets, c.Sets, i.Sets}, {d.policies, c.Policies, i.Policies}} {
		for name, want := range group.want {
			obj := group.live[name]
			if !Current(obj, want.GetKind()) || group.pins[name] != "" && group.pins[name] != obj.GetUID() {
				i.Revision = ""
				continue
			}
			// An upgrade may first observe a previously revoked policy. Pin
			// its UID too, without declaring that release ready.
			if obj.GetKind() == policyKind && stringAt(obj, "spec", "desiredState") == "Revoked" {
				i.Revision = ""
				obj = obj.DeepCopy()
				if err := unstructured.SetNestedField(obj.Object, "Active", "spec", "desiredState"); err != nil {
					return err
				}
			}
			if !matchesBuiltin(obj) {
				i.Revision = ""
				continue
			}
			group.pins[name] = obj.GetUID()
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

// SystemGrantReconciler runs separately from projection so a temporarily
// unavailable receiver never delays withdrawals or the network readiness probe.
type SystemGrantReconciler struct {
	Registry               Registry
	Installation, Executor types.UID
}

func (w SystemGrantReconciler) Reconcile(ctx context.Context, _ reconcile.Request) (reconcile.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	a, err := w.Registry.Guarded(ctx, w.Installation)
	if err != nil {
		return reconcile.Result{}, err
	}
	if w.Executor == "" || a.Writers[Executor] != w.Executor || a.WithdrawOnly() {
		return reconcile.Result{}, fmt.Errorf("invalid system grant executor")
	}
	d, err := builtins()
	if err != nil {
		return reconcile.Result{}, err
	}
	if a.inventory.Digest != d.digest || !a.Fences["os-framework"].Mesh {
		return reconcile.Result{RequeueAfter: 3 * time.Second}, nil
	}
	c, err := w.Registry.systemCatalog(ctx)
	if err != nil {
		return reconcile.Result{}, err
	}
	pending, err := w.Registry.ensureBuiltins(ctx, d, c, a.inventory)
	if err != nil {
		return reconcile.Result{}, err
	}
	if pending {
		return reconcile.Result{RequeueAfter: 3 * time.Second}, nil
	}
	return reconcile.Result{RequeueAfter: 30 * time.Second}, nil
}

func (r Registry) ensureBuiltins(ctx context.Context, d declarations, c Catalog, pins builtinInventory) (bool, error) {
	var failures []error
	pending := false
	ensure := func(resource string, want, live *unstructured.Unstructured) bool {
		id := pins.pin(want)
		if live == nil && id == "" {
			if resource == "appcapabilitysets" {
				for _, p := range c.Policies {
					if stringAt(p, "spec", "system", "targetRef") == want.GetName() {
						failures = append(failures, fmt.Errorf("missing referenced capability set %s", want.GetName()))
						return false
					}
				}
			}
			obj, err := r.resource(resource).Create(ctx, want.DeepCopy(), metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
			if err != nil {
				if apierrors.IsAlreadyExists(err) || apierrors.IsServiceUnavailable(err) || apierrors.IsTimeout(err) {
					pending = true
				} else {
					failures = append(failures, fmt.Errorf("create %s %s: %w", resource, want.GetName(), err))
				}
				return false
			}
			live = obj
		}
		if !Current(live, want.GetKind()) || live.GetName() != want.GetName() || id != "" && live.GetUID() != id || !matchesBuiltin(live) {
			failures = append(failures, fmt.Errorf("missing, conflicting or revoked system grant %s", want.GetName()))
			return false
		}
		return true
	}
	for _, name := range slices.Sorted(maps.Keys(d.sets)) {
		if !ensure("appcapabilitysets", d.sets[name], c.Sets[name]) {
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(d.policies)) {
			if stringAt(d.policies[key], "spec", "system", "targetRef") == name {
				ensure("appaccesspolicies", d.policies[key], c.Policies[key])
			}
		}
	}
	return pending, errors.Join(failures...)
}

// BuiltinPolicies returns only the reviewed, UID-pinned declarations for the
// current release. Consumers must still check each caller and its live status.
func (a Authority) BuiltinPolicies(ctx context.Context, r Registry, revision string) (Catalog, error) {
	d, err := builtins()
	if err != nil || revision == "" || a.withdrawOnly || a.inventory.Revision != revision || a.inventory.Digest != d.digest {
		return Catalog{}, fmt.Errorf("waiting for system grant registration")
	}
	c, err := r.systemCatalog(ctx)
	if err != nil {
		return Catalog{}, err
	}
	out := Catalog{Sets: map[string]*unstructured.Unstructured{}, Policies: map[string]*unstructured.Unstructured{}}
	for _, group := range []struct {
		want, live, result map[string]*unstructured.Unstructured
	}{{d.sets, c.Sets, out.Sets}, {d.policies, c.Policies, out.Policies}} {
		for name, want := range group.want {
			o := group.live[name]
			if !Current(o, want.GetKind()) || !matchesBuiltin(o) || !Published(o) || a.inventory.pin(want) != o.GetUID() {
				return Catalog{}, fmt.Errorf("unavailable system grant %s", name)
			}
			group.result[name] = o
		}
	}
	return out, nil
}
