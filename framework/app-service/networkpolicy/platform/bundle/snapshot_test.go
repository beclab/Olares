package bundle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type memoryReader struct {
	root      *unstructured.Unstructured
	services  map[string]*unstructured.Unstructured
	reads     []string
	afterRead func()
}

func (m *memoryReader) Root(context.Context) (*unstructured.Unstructured, error) {
	if m.root == nil {
		return nil, errors.New("root missing")
	}
	return m.root, nil
}
func (m *memoryReader) Service(_ context.Context, name string) (*unstructured.Unstructured, error) {
	m.reads = append(m.reads, name)
	if m.afterRead != nil {
		m.afterRead()
	}
	if o := m.services[name]; o != nil {
		return o, nil
	}
	return nil, errors.New("missing version")
}

func object(kind, name, uid string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "traffic.olares.io/v1alpha1", "kind": kind,
		"metadata": map[string]any{"name": name, "uid": uid, "generation": int64(1),
			"annotations": map[string]any{"traffic.olares.io/bootstrap-uid": "install"}},
		"spec": spec,
	}}
}

func rootSpec(m *memoryReader) map[string]any { return m.root.Object["spec"].(map[string]any) }
func references(m *memoryReader) []any        { return rootSpec(m)["services"].([]any) }

func fixture(t *testing.T, specs ...map[string]any) (*memoryReader, Selection) {
	t.Helper()
	var names []string
	var refs []any
	m := &memoryReader{services: map[string]*unstructured.Unstructured{}}
	for _, spec := range specs {
		s := spec["service"].(string)
		name := s + "-v1"
		d, err := ServiceDigest(spec)
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, map[string]any{"service": s, "name": name, "uid": "uid-" + s, "digest": d})
		m.services[name] = object("ServiceTrafficPolicy", name, "uid-"+s, spec)
		names = append(names, s)
	}
	spec := map[string]any{"services": refs, "defaultDeny": true}
	m.root = object("PlatformTrafficPolicy", "platform", "root", spec)
	d, err := RootDigest(spec)
	if err != nil {
		t.Fatal(err)
	}
	return m, Selection{Version{"install", "root", 1, d}, names}
}

func TestResolveImmutableSelection(t *testing.T) {
	m, s := fixture(t, map[string]any{"service": "vault"}, map[string]any{"service": "auth", "paths": []any{"/one", "/two"}})
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Resolve(cancelled, m, s); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled job read the root")
	}
	m.services["auth-next"] = object("ServiceTrafficPolicy", "auth-next", "other", nil)
	m.root.SetResourceVersion("2")
	m.root.Object["status"] = map[string]any{"loadedGeneration": int64(10)}
	slices.Reverse(references(m))
	got, err := Resolve(t.Context(), m, s)
	if err != nil || got.Version() != s.Version || !slices.Equal(m.reads, []string{"auth-v1", "vault-v1"}) {
		t.Fatalf("invalid selection: %v, reads %v", err, m.reads)
	}
	if _, ok := got.Service("auth-next"); ok {
		t.Fatal("unselected candidate used")
	}
	m.services["auth-v1"].Object["spec"] = nil
	if spec, ok := got.Service("auth"); !ok || spec != `{"paths":["/one","/two"],"service":"auth"}` {
		t.Fatal("snapshot reused caller data")
	}
}

func TestResolveRejectsMismatch(t *testing.T) {
	for _, test := range []string{"root absent", "root replaced", "root scope", "root changed", "default allow", "generation", "wrong installation", "missing", "different", "duplicate", "deleted", "wrong uid", "wrong kind", "cross install", "tampered", "identity", "race", "cancel", "wrong receiver"} {
		t.Run(test, func(t *testing.T) {
			m, s := fixture(t, map[string]any{"service": "auth"}, map[string]any{"service": "vault"})
			child := m.services["vault-v1"]
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch test {
			case "root absent":
				m.root = nil
			case "root replaced":
				m.root.SetUID("replacement")
			case "root scope":
				m.root.SetNamespace("wrong")
			case "root changed":
				rootSpec(m)["proxyPort"] = int64(9999)
			case "default allow":
				rootSpec(m)["defaultDeny"] = false
			case "generation":
				s.Version.Generation = 0
			case "wrong installation":
				s.Version.Installation = "elsewhere"
			case "missing":
				delete(m.services, "vault-v1")
			case "different":
				s.Services[1] = "files"
			case "duplicate":
				references(m)[1] = references(m)[0]
			case "deleted":
				now := meta.Now()
				child.SetDeletionTimestamp(&now)
			case "wrong uid":
				child.SetUID("another")
			case "wrong kind":
				child.SetKind("Pod")
			case "cross install":
				child.SetAnnotations(map[string]string{installAnnotation: "other"})
			case "tampered":
				child.Object["spec"].(map[string]any)["method"] = "*"
			case "identity":
				s.Services = s.Services[:1]
			case "race":
				m.afterRead = func() { m.root.SetGeneration(2) }
			case "cancel":
				m.afterRead = cancel
			case "wrong receiver":
				spec := map[string]any{"service": "files"}
				child.Object["spec"] = spec
				digest, err := ServiceDigest(spec)
				if err != nil {
					t.Fatal(err)
				}
				references(m)[1].(map[string]any)["digest"] = digest
				s.Version.Digest, err = RootDigest(rootSpec(m))
				if err != nil {
					t.Fatal(err)
				}
			}
			got, err := Resolve(ctx, m, s)
			if err == nil || got.Version() != (Version{}) || got.specs != nil {
				t.Fatalf("partial selection escaped: %v", err)
			}
			if test == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestCanonicalContent(t *testing.T) {
	m, _ := fixture(t, map[string]any{"service": "auth"}, map[string]any{"service": "vault"})
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"unknown", true}, {"service", "auth"}, {"service", "A"}, {"name", "auth-v1"}, {"uid", "uid-auth"}, {"uid", ""},
		{"digest", "sha256:" + strings.Repeat("X", 64)}, {"digest", "wrong"},
	} {
		c := m.root.DeepCopy().Object["spec"].(map[string]any)
		c["services"].([]any)[1].(map[string]any)[tc.key] = tc.value
		if _, err := RootDigest(c); err == nil {
			t.Errorf("accepted %v", tc)
		}
	}
	if _, err := RootDigest(nil); err == nil {
		t.Fatal("empty selection")
	}
	if _, err := Resolve(t.Context(), nil, Selection{}); err == nil {
		t.Fatal("missing reader")
	}
	first := references(m)[0].(map[string]any)
	first["service"], first["name"] = "vault", "vault-v2"
	if _, err := RootDigest(rootSpec(m)); err == nil {
		t.Fatal("selected two versions of one service")
	}
	var deep any = true
	for range 66 {
		deep = []any{deep}
	}
	for _, v := range []any{nil, 1.2, "\xff", map[string]any{"\xff": true}, []any{nil}, map[string]any(nil), []any(nil), deep, strings.Repeat("x", MaxSpecBytes)} {
		if _, err := ServiceDigest(map[string]any{"data": v}); err == nil {
			t.Fatal("invalid value accepted")
		}
	}
}

func TestResolutionBudgets(t *testing.T) {
	specs := make([]map[string]any, MaxServices)
	for i := range specs {
		specs[i] = map[string]any{"service": fmt.Sprintf("s%d", i)}
	}
	m, s := fixture(t, specs...)
	if _, err := Resolve(t.Context(), m, s); err != nil {
		t.Fatal(err)
	}
	rootSpec(m)["services"] = append(references(m), nil)
	if _, err := RootDigest(rootSpec(m)); err == nil {
		t.Fatal("service count exceeded")
	}
	// Adjust padding while preserving fixed-size digest references.
	sized := func(n int) map[string]any {
		return map[string]any{"service": "x", "pad": strings.Repeat("p", n-len(`{"pad":"","service":"x"}`))}
	}
	for _, n := range []int{MaxSpecBytes - 1, MaxSpecBytes, MaxSpecBytes + 1} {
		_, err := ServiceDigest(sized(n))
		if (err == nil) != (n <= MaxSpecBytes) {
			t.Fatalf("size %d: %v", n, err)
		}
	}
	specs = specs[:8]
	for i := range specs {
		specs[i] = sized(MaxSpecBytes - 1)
		specs[i]["service"] = fmt.Sprintf("s%d", i)
	}
	m, _ = fixture(t, specs...)
	_, _, rootSize, err := canonicalRoot(rootSpec(m))
	if err != nil {
		t.Fatal(err)
	}
	for _, delta := range []int{-1, 0, 1} {
		specs[0] = sized(MaxSpecBytes - 1 - rootSize + delta)
		specs[0]["service"] = "s0"
		m, s = fixture(t, specs...)
		_, err = Resolve(t.Context(), m, s)
		if (err == nil) != (delta <= 0) {
			t.Fatalf("aggregate delta %d: %v", delta, err)
		}
	}
}
