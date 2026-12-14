package platform

import (
	"encoding/json"
	"k8s.io/apimachinery/pkg/types"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestPlatformPolicyValidation(t *testing.T) {
	seed, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	_, initial, err := Compile(seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(map[string]any)
	}{
		{"unknown caller", func(s map[string]any) { s["protectedHTTP"].([]any)[0].(map[string]any)["callerRef"] = "unknown" }},
		{"ambiguous HTTP route", func(s map[string]any) {
			rows := s["protectedHTTP"].([]any)
			copy := map[string]any{}
			for k, v := range rows[0].(map[string]any) {
				copy[k] = v
			}
			copy["id"] = "second"
			s["protectedHTTP"] = append(rows, copy)
		}},
		{"default service account", func(s map[string]any) {
			s["callers"].(map[string]any)["app-service-runtime"].(map[string]any)["serviceAccount"] = "default"
		}},
		{"unrestricted template execution", func(s map[string]any) {
			m := s["meshManifests"].(map[string]any)["nonce-mesh"].(map[string]any)
			m["definition"] = m["definition"].(string) + "{{ template \"profile\" . }}"
		}},
		{"nested template", func(s map[string]any) {
			m := s["meshManifests"].(map[string]any)["nonce-mesh"].(map[string]any)
			m["definition"] = m["definition"].(string) + "{{define \"alternate\"}}x{{end}}"
		}},
		{"egress in ingress profile", func(s map[string]any) {
			m := s["ingressManifests"].(map[string]any)["tapr-http"].(map[string]any)["objects"].([]any)[0].(map[string]any)
			m["spec"].(map[string]any)["policyTypes"] = []any{"Egress"}
		}},
		{"unexpected spec fields", func(s map[string]any) { s["misspelledField"] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := seed.DeepCopy()
			tc.edit(o.Object["spec"].(map[string]any))
			if _, _, err := Compile(o); err == nil {
				t.Fatal("invalid policy compiled")
			}
		})
	}
	spec := seed.Object["spec"].(map[string]any)
	manifest := spec["meshManifests"].(map[string]any)["bfl-api-mtls"].(map[string]any)
	raw := manifest["definition"].(string)
	updated := strings.Replace(raw, "bfl-wizard", "custom-wizard", 1)
	if raw == updated {
		t.Fatal("missing policy identity fixture")
	}
	manifest["definition"] = updated
	rev, digest, err := Compile(seed)
	if err != nil || digest == initial {
		t.Fatalf("expected new validated revision: %v", err)
	}
	rev.Activate()
	if got := rules.MeshManifest("bfl-api-mtls"); got != updated {
		t.Fatal("compiled policy ignored CR changes")
	}
}

func TestBootstrapNeverReseedsAnEnrolledCluster(t *testing.T) {
	// A vanished or replaced singleton is an error until the recorded CR is restored.
	o, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	o.SetUID("original")
	o.SetGeneration(1)
	pins := map[string]types.UID{"root": "root"}
	for _, id := range serviceNames() {
		pins[id] = types.UID(id)
	}
	pinned, _ := json.Marshal(pins)
	o.SetAnnotations(map[string]string{"traffic.olares.io/bootstrap-uid": "installation"})
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: controller, Namespace: "kube-system", UID: "installation", Labels: map[string]string{"app.kubernetes.io/managed-by": controller}, Annotations: map[string]string{marker: "pending"}}}
	kube := kubefake.NewSimpleClientset(cm)
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), o)
	ctx := t.Context()
	if _, err := Bootstrap(ctx, kube, dc); err == nil {
		t.Fatal("unbundled pending installation adopted a singleton")
	}
	// Simulate a completed installation. Disabling the environment flag must
	// not reenable the legacy singleton or seed it on a missing CR.
	cm.Annotations = map[string]string{marker: "original", Pins: string(pinned), FirstDigest: "sha256:" + strings.Repeat("a", 64)}
	if _, err = kube.CoreV1().ConfigMaps("kube-system").Update(ctx, cm, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	persisted, err := Bootstrap(ctx, kube, dc)
	if err != nil || persisted.GetUID() != o.GetUID() {
		t.Fatalf("initialization: %v", err)
	}
	api := dc.Resource(Resource)
	if err := api.Delete(ctx, Name, meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = Bootstrap(ctx, kube, dc); !apierrors.IsNotFound(err) {
		t.Fatalf("deleted policy was resurrected: %v", err)
	}
	replacement := o.DeepCopy()
	replacement.SetUID("replacement")
	if _, err = api.Create(ctx, replacement, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = Bootstrap(ctx, kube, dc); err == nil {
		t.Fatal("untrusted policy replacement was adopted")
	}
}
