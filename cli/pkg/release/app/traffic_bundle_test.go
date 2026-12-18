//go:build trafficbundle

package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/internal/meshtest"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"
)

// This test needs a full release checkout. Exercise the actual packager and
// Helm sorting, which can drop or overwrite resources before installation.
func TestTrafficBundle(t *testing.T) {
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	dist := t.TempDir()
	if err := NewManager(root, dist).Package(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dist, "wizard/config/apps/systemserver")); !os.IsNotExist(err) {
		t.Fatalf("retired proxy chart packaged: %v", err)
	}
	var installed []runtime.Object
	var entry, launcher *unstructured.Unstructured
	guards := []string{"access-storage.olares.io", "lifecycle-credentials.olares.io"}
	values := map[string]any{"rootPath": "/data", "sharedlib": "/lib", "userspace": map[string]any{}, "bfl": map[string]any{"username": "alice"}}
	for _, tc := range []struct{ path, ns, resource string }{
		{"settings", "os-framework", "CustomResourceDefinition/appaccesspolicies.access.olares.io"},
		{"os-framework", "os-framework", "StatefulSet/app-service"},
		{"os-platform", "os-platform", "Deployment/tapr-middleware"},
		{"launcher", "user-space-alice", "StatefulSet/bfl"},
		{"apps/auth", "user-space-alice", "Deployment/authelia-deployment"},
		{"apps/system-apps", "user-space-alice", "Deployment/olares-app-deployment"},
	} {
		c, err := loader.Load(filepath.Join(dist, "wizard/config", tc.path))
		if err != nil {
			t.Fatal(err)
		}
		// Check the packaged sources before testing both release paths.
		templates := map[string][][]byte{}
		for _, file := range c.Templates {
			name := filepath.Base(file.Name)
			templates[name] = append(templates[name], file.Data)
		}
		check := func(name string) []byte {
			t.Helper()
			if len(templates[name]) != 1 {
				t.Fatalf("%s expected one packaged %s, got %d", tc.path, name, len(templates[name]))
			}
			return templates[name][0]
		}
		switch tc.path {
		case "os-framework":
			check("access-storage-guard.yaml")
			check("lifecycle-credentials.yaml")
			check("traffic-controller.yaml")
			check("appservice_runtime.yaml")
			check("appservice_dependencies.yaml")
		case "settings":
			if len(templates["access-preflight.yaml"]) != 0 {
				t.Fatal("settings must ship access CRDs without an installation template")
			}
			for _, plural := range []string{"appcapabilitysets", "appaccessrequests", "appaccesspolicies"} {
				name := plural + ".access.olares.io.yaml"
				source, err := os.ReadFile(filepath.Join("framework/app-service/.olares/config/cluster/crds", name))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(check(name), source) {
					t.Fatalf("packaging changed %s", name)
				}
				crd := new(unstructured.Unstructured)
				if err := yaml.Unmarshal(source, crd); err != nil {
					t.Fatal(err)
				}
				crd.Object["status"] = map[string]any{"storedVersions": []any{"v1alpha2"}, "conditions": []any{map[string]any{"type": "Established", "status": "True"}}}
				installed = append(installed, crd)
			}
		}
		for _, upgrade := range []bool{false, true} {
			opts := chartutil.ReleaseOptions{Name: "review", Namespace: tc.ns, Revision: 1, IsInstall: !upgrade, IsUpgrade: upgrade}
			v, err := chartutil.ToRenderValues(c, values, opts, nil)
			if err != nil {
				t.Fatal(err)
			}
			var files map[string]string
			if tc.path == "os-framework" {
				_, err = engine.RenderWithClientProvider(c, v, meshtest.NewLookup(installed...))
				if err == nil {
					t.Fatal("framework accepted missing controller identity")
				}
				files, entry = checkEntryFramework(t, dist, c, installed, upgrade)
				err = nil
			} else if tc.path == "launcher" || tc.path == "apps/system-apps" {
				objects := []runtime.Object{meshtest.Namespace("test-install"), entry}
				if tc.path == "launcher" && upgrade {
					objects = append(objects, launcher)
				}
				files, err = engine.RenderWithClientProvider(c, v, meshtest.NewLookup(objects...))
			} else {
				files, err = engine.Render(c, v)
			}
			if err != nil {
				t.Fatal(err)
			}
			for k := range files {
				if strings.HasSuffix(k, "NOTES.txt") {
					delete(files, k)
				}
			}
			_, ms, err := releaseutil.SortManifests(files, chartutil.DefaultVersionSet, releaseutil.InstallOrder)
			if err != nil {
				t.Fatal(err)
			}
			checkSystemAppPaths(t, tc.path, ms, "alice")
			seen := map[string]int{}
			n := 0
			for _, m := range ms {
				if m.Head == nil || m.Head.Metadata == nil {
					continue
				}
				key := m.Head.Kind + "/" + m.Head.Metadata.Name
				if key == "StatefulSet/bfl" && !upgrade {
					launcher = new(unstructured.Unstructured)
					if err := yaml.Unmarshal([]byte(m.Content), launcher); err != nil {
						t.Fatal(err)
					}
					a := launcher.GetAnnotations()
					a["meta.helm.sh/release-name"] = opts.Name
					launcher.SetAnnotations(a)
				}
				if key == tc.resource {
					n++
				}
				if m.Head.Kind == "CustomResourceDefinition" && strings.HasSuffix(key, ".access.olares.io") {
					if tc.path != "settings" {
						t.Fatalf("unexpected owner for %s", key)
					}
					seen[m.Head.Metadata.Name]++
				}
				if tc.path == "os-framework" {
					seen[key]++
				}
				if key == "StatefulSet/app-service" || key == "Deployment/lldap" {
					var obj unstructured.Unstructured
					if err := yaml.Unmarshal([]byte(m.Content), &obj.Object); err != nil {
						t.Fatal(err)
					}
					sa, _, _ := unstructured.NestedString(obj.Object, "spec", "template", "spec", "serviceAccountName")
					if key == "StatefulSet/app-service" && sa != "app-service-runtime" {
						t.Fatalf("wrong runtime identity %q", sa)
					}
					if key == "Deployment/lldap" {
						seen[key]++
						if sa != "lldap" || !strings.Contains(m.Content, "beclab/lldap@sha256:f418928abb967bdd5307e1db5cb41953c63864541f1c28f1b86398ce653ce2f3") {
							t.Fatalf("incompatible runtime authenticator on upgrade=%t", upgrade)
						}
					}
				}
				switch key {
				case "Deployment/access-approver", "Deployment/access-issuer", "ServiceAccount/access-approver", "ServiceAccount/access-issuer",
					"Role/access-approver", "Role/access-issuer", "RoleBinding/access-approver", "RoleBinding/access-issuer",
					"Deployment/system-server", "ServiceAccount/user-backend", "ClusterRole/olares-legacy-ingress", "Namespace/os-app-access", "ServiceAccount/olares-traffic-policy-controller":
					t.Fatalf("duplicate bootstrap or retired resource %s in %s", key, tc.path)
				case "Lease/olares-traffic-policy-controller":
					t.Fatalf("%s upgrade=%t must not install a traffic executor Lease", tc.path, upgrade)
				case "Service/app-gateway-l4-mtls", "Service/market-open":
					if entry == nil || (key == "Service/app-gateway-l4-mtls" && tc.path != "os-framework") || (key == "Service/market-open" && tc.path != "apps/system-apps") {
						t.Fatalf("unexpected %s in %s", key, tc.path)
					}
				case "Deployment/olares-traffic-policy-controller", "ServiceAccount/access-publisher":
					t.Fatalf("%s activated without approved installation inputs", key)
				}
			}
			if tc.path == "os-framework" {
				required := []string{"ClusterRole/olares-application-credentials", "ServiceAccount/app-service-runtime", "ServiceAccount/access-registrar", "Role/olares-traffic-policy-controller", "RoleBinding/olares-traffic-policy-controller", "ServiceAccount/authelia-backend"}
				for _, guard := range guards {
					required = append(required, "ValidatingAdmissionPolicy/"+guard, "ValidatingAdmissionPolicyBinding/"+guard)
				}
				for _, key := range required {
					if seen[key] != 1 {
						t.Errorf("%s upgrade=%t rendered %d copies of %s", tc.path, upgrade, seen[key], key)
					}
				}
			}
			if tc.path == "settings" {
				if len(seen) != 3 {
					t.Fatalf("expected three access CRDs, got %d", len(seen))
				}
				for _, plural := range []string{"appcapabilitysets", "appaccessrequests", "appaccesspolicies"} {
					if seen[plural+".access.olares.io"] != 1 {
						t.Errorf("missing or duplicate %s", plural)
					}
				}
			}
			if tc.path == "os-platform" && seen["Deployment/lldap"] != 1 {
				t.Fatal("missing LLDAP deployment")
			}
			if n != 1 {
				t.Errorf("%s upgrade=%t rendered %d copies of %s", tc.path, upgrade, n, tc.resource)
			}
			t.Logf("%s upgrade=%t rendered %d manifests", tc.path, upgrade, len(ms))
		}
	}
}

func TestTrafficBundleKeepsUnrelatedChartInputs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "framework/other/.olares/config/user/helm-charts/sample")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "values.yaml"), []byte("defaults: true"), 0600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := NewManager(root, out).packageModule("framework"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "wizard/config/apps/sample/values.yaml")); err != nil {
		t.Fatal(err)
	}
}
