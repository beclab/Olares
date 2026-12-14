// Package bundle compares immutable, receiver-owned policies offline. Resolving
// a selection verifies content and identity, never grants or activates access.
package bundle

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	apiVersion        = "traffic.olares.io/v1alpha1"
	installAnnotation = "traffic.olares.io/bootstrap-uid"
	MaxServices       = 64
	MaxSpecBytes      = 1 << 20
	MaxBundleBytes    = 8 << 20
)

// Reader returns private, decoded Kubernetes objects. Only names explicitly
// selected by the root are looked up. It deliberately has no write methods.
type Reader interface {
	Root(context.Context) (*unstructured.Unstructured, error)
	Service(context.Context, string) (*unstructured.Unstructured, error)
}

// Version must come from an independently checked selection. In particular,
// a digest self-reported by a candidate is not evidence of approval.
type Version struct {
	Installation, Root types.UID
	Generation         int64
	Digest             string
}

// Selection lists the required receivers independently of the observed root.
// Removing one requires an explicit change to the reviewed set.
type Selection struct {
	Version  Version
	Services []string
}

// Snapshot owns its content even when the source reuses a cache.
type Snapshot struct {
	version Version
	specs   map[string]string
}

func (s Snapshot) Version() Version { return s.version }

func (s Snapshot) Service(name string) (string, bool) {
	spec, ok := s.specs[name]
	return spec, ok
}

type reference struct {
	service, name string
	uid           types.UID
	digest        string
}

// Kubernetes unstructured JSON numbers must be int64 for this format. Bound
// depth before encoding and reject nulls, floats and non-JSON values.
func validValue(v any, depth int) bool {
	if depth > 64 {
		return false
	}
	switch x := v.(type) {
	case string:
		return utf8.ValidString(x)
	case bool, int64:
		return true
	case []any:
		if x == nil {
			return false
		}
		for _, e := range x {
			if !validValue(e, depth+1) {
				return false
			}
		}
	case map[string]any:
		if x == nil {
			return false
		}
		for key, e := range x {
			if !utf8.ValidString(key) || !validValue(e, depth+1) {
				return false
			}
		}
	default:
		return false
	}
	return true
}

func encode(spec map[string]any) ([]byte, string, error) {
	if !validValue(spec, 0) {
		return nil, "", fmt.Errorf("invalid policy data")
	}
	raw, err := json.Marshal(spec)
	if err != nil || len(raw) > MaxSpecBytes {
		return nil, "", fmt.Errorf("invalid policy encoding or spec size")
	}
	return raw, fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), nil
}

// ServiceDigest hashes only the normalized service spec. The API envelope
// and per-installation UIDs are verified separately.
func ServiceDigest(spec map[string]any) (string, error) {
	_, digest, err := encode(spec)
	return digest, err
}

func field(obj map[string]any, key string) string {
	v, _ := obj[key].(string)
	return v
}

func canonicalRoot(spec map[string]any) ([]reference, string, int, error) {
	if spec["defaultDeny"] != true {
		return nil, "", 0, fmt.Errorf("platform default deny required")
	}
	rows, _ := spec["services"].([]any)
	if len(rows) == 0 || len(rows) > MaxServices {
		return nil, "", 0, fmt.Errorf("invalid number of selected services")
	}
	ordered := make([]any, len(rows))
	refs := make([]reference, 0, len(rows))
	names := map[string]bool{}
	uids := map[types.UID]bool{}
	for i, raw := range rows {
		item, _ := raw.(map[string]any)
		r := reference{field(item, "service"), field(item, "name"), types.UID(field(item, "uid")), field(item, "digest")}
		if len(item) != 4 || len(validation.IsDNS1123Label(r.service)) != 0 || len(validation.IsDNS1123Label(r.name)) != 0 ||
			!strings.HasPrefix(r.name, r.service+"-") || r.uid == "" || names[r.name] || uids[r.uid] || !validDigest(r.digest) {
			return nil, "", 0, fmt.Errorf("invalid or duplicate service reference at index %d", i)
		}
		names[r.name] = true
		uids[r.uid] = true
		refs = append(refs, r)
	}
	slices.SortFunc(refs, func(a, b reference) int { return cmp.Compare(a.service, b.service) })
	for i, r := range refs {
		if i > 0 && refs[i-1].service == r.service {
			return nil, "", 0, fmt.Errorf("multiple selected versions of %s", r.service)
		}
		ordered[i] = map[string]any{"service": r.service, "name": r.name, "uid": string(r.uid), "digest": r.digest}
	}
	normalized := maps.Clone(spec)
	normalized["services"] = ordered
	raw, digest, err := encode(normalized)
	return refs, digest, len(raw), err
}

func validDigest(s string) bool {
	h, ok := strings.CutPrefix(s, "sha256:")
	if !ok || len(h) != 64 {
		return false
	}
	for _, r := range h {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// RootDigest binds all global fields and exact child references. Only the
// order of service references is insignificant.
func RootDigest(spec map[string]any) (string, error) {
	_, digest, _, err := canonicalRoot(spec)
	return digest, err
}

func bound(o *unstructured.Unstructured, kind, name string, uid, install types.UID) bool {
	return o != nil && o.GetAPIVersion() == apiVersion && o.GetKind() == kind && o.GetName() == name &&
		o.GetNamespace() == "" && o.GetUID() == uid && uid != "" && o.GetDeletionTimestamp() == nil &&
		install != "" && o.GetAnnotations()[installAnnotation] == string(install)
}

func selectedRoot(ctx context.Context, reader Reader, v Version) ([]reference, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	root, err := reader.Root(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("read platform root: %w", err)
	}
	if !bound(root, "PlatformTrafficPolicy", "platform", v.Root, v.Installation) || v.Generation <= 0 || root.GetGeneration() != v.Generation {
		return nil, 0, fmt.Errorf("platform root identity or generation changed")
	}
	spec, _ := root.Object["spec"].(map[string]any)
	refs, digest, size, err := canonicalRoot(spec)
	if err != nil {
		return nil, 0, err
	}
	if digest != v.Digest {
		return nil, 0, fmt.Errorf("unapproved root content")
	}
	return refs, size, nil
}

// Resolve reads one complete selection and checks the root again after all
// immutable children have been read. This is not a transaction over live
// workload identities, which must be revalidated before any publication.
func Resolve(ctx context.Context, reader Reader, selection Selection) (Snapshot, error) {
	if reader == nil {
		return Snapshot{}, fmt.Errorf("missing policy reader")
	}
	v := selection.Version
	refs, size, err := selectedRoot(ctx, reader, v)
	if err != nil {
		return Snapshot{}, err
	}
	if len(selection.Services) != len(refs) {
		return Snapshot{}, fmt.Errorf("incomplete service set")
	}
	required := slices.Clone(selection.Services)
	slices.Sort(required)
	for i, r := range refs {
		if r.service != required[i] {
			return Snapshot{}, fmt.Errorf("different service set")
		}
	}
	specs := make(map[string]string, len(refs))
	for _, r := range refs {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		o, err := reader.Service(ctx, r.name)
		if err != nil {
			return Snapshot{}, fmt.Errorf("read service %s: %w", r.service, err)
		}
		if !bound(o, "ServiceTrafficPolicy", r.name, r.uid, v.Installation) {
			return Snapshot{}, fmt.Errorf("unbound service %s", r.service)
		}
		spec, _ := o.Object["spec"].(map[string]any)
		raw, digest, err := encode(spec)
		if err != nil || field(spec, "service") != r.service || digest != r.digest {
			return Snapshot{}, fmt.Errorf("invalid content for service %s", r.service)
		}
		size += len(raw)
		if size > MaxBundleBytes {
			return Snapshot{}, fmt.Errorf("selected policies exceed the aggregate budget")
		}
		specs[r.service] = string(raw)
	}
	if _, _, err := selectedRoot(ctx, reader, v); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{version: v, specs: specs}, nil
}
