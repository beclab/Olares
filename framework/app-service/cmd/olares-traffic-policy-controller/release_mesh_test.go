package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Exercise Helm's real lookup of the source UID, persisted release metadata,
// and reconciliation by the restricted controller against the bundled CRDs.
func verifyReleaseMesh(t *testing.T, ctx context.Context, cfg *rest.Config, c client.Client) {
	t.Helper()
	crd := "../../../app-gateway/.olares/config/cluster/crds/meshtlsauthentications.policy.linkerd.io.yaml"
	if _, err := envtest.InstallCRDs(cfg, envtest.CRDInstallOptions{Paths: []string{crd}, ErrorIfPathMissing: true}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"os-framework", "os-gateway", "os-protected", "user-space-bob", "user-system-alice", "user-system-bob"} {
		err := c.Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name}})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		}
	}
	enroll := func(dir, release, namespace string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, "traffic-policy-enrollment.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		ch := &chart.Chart{Metadata: &chart.Metadata{Name: "enroll"}, Templates: []*chart.File{{Name: "templates/enroll.yaml", Data: raw}}}
		input, err := chartutil.ToRenderValues(ch, nil, chartutil.ReleaseOptions{Name: release, Namespace: namespace}, nil)
		if err != nil {
			t.Fatal(err)
		}
		e := engine.New(cfg)
		files, err := e.Render(ch, input)
		if err != nil {
			t.Fatal(err)
		}
		manifest := files["enroll/templates/enroll.yaml"]
		if strings.TrimSpace(manifest) == "" {
			t.Fatalf("missing enrollment manifest for %s", release)
		}
		if strings.Contains(manifest, "traffic.olares.io/mesh-options") || strings.Contains(manifest, "traffic.olares.io/receiver-pinned") {
			t.Fatal("release attempted to configure the controller policy")
		}
		d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
		for {
			o := &unstructured.Unstructured{}
			err := d.Decode(o)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(o.Object) == 0 {
				continue
			}
			if o.GetKind() != "ClusterRole" && o.GetKind() != "RoleBinding" {
				t.Fatalf("unexpected Helm object %s", o.GetKind())
			}
			ann := o.GetAnnotations()
			if ann == nil {
				ann = map[string]string{}
			}
			if strings.HasPrefix(release, "systemserver") {
				// Old metadata must never change the built-in profile.
				ann["traffic.olares.io/mesh-options"] = "obsolete"
			}
			ann["meta.helm.sh/release-name"] = release
			ann["meta.helm.sh/release-namespace"] = namespace
			o.SetAnnotations(ann)
			ls := o.GetLabels()
			if ls == nil {
				ls = map[string]string{}
			}
			ls[catalog.OwnerLabel] = "Helm"
			o.SetLabels(ls)
			if err := c.Create(ctx, o); err != nil {
				t.Fatalf("enroll %s: %v", release, err)
			}
		}
	}
	enroll("../../.olares/config/cluster/deploy", "os-framework", "os-framework")
	profiles := []struct{ name, dir string }{
		{"launcher", "../../../bfl/.olares/config/launcher/charts/launcher-policy/templates"},
		{"infisical", "../../../infisical/.olares/config/user/helm-charts/infisical/templates"},
		{"systemserver", "../../../system-server/.olares/config/user/helm-charts/systemserver/templates"},
		{"system-apps", "../../../../apps/.olares/config/user/helm-charts/system-apps/templates"},
	}
	for _, tenant := range []string{"alice", "bob"} {
		for _, p := range profiles {
			release := p.name
			if tenant == "bob" || p.name == "launcher" {
				release += "-" + tenant
			}
			enroll(p.dir, release, "user-space-"+tenant)
		}
		command := []string{"/system-server", "-v", "6"}
		if tenant == "bob" {
			// A receiver that still requires canonical Provider references.
			command = append(command, "--provider-http-mesh-tenant=$(OWNER)")
		}
		labels := map[string]string{"app": "systemserver"}
		receiver := &apps.Deployment{
			ObjectMeta: meta.ObjectMeta{Name: "system-server", Namespace: "user-system-" + tenant},
			Spec: apps.DeploymentSpec{
				Selector: &meta.LabelSelector{MatchLabels: labels},
				Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: labels},
					Spec: core.PodSpec{Containers: []core.Container{{Name: "system-server", Image: "fixture", Command: command}}}},
			},
		}
		if err := c.Create(ctx, receiver); err != nil {
			t.Fatal(err)
		}
	}
	read := func(kind, ns, name string) (*unstructured.Unstructured, error) {
		t.Helper()
		group, version := "policy.linkerd.io", "v1alpha1"
		if kind == "Server" {
			version = "v1beta3"
		} else if kind == "HTTPRoute" {
			group, version = "gateway.networking.k8s.io", "v1"
		}
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(schema.GroupVersionKind{Group: group, Version: version, Kind: kind})
		err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, o)
		return o, err
	}
	check := func(kind, ns, name string) (*unstructured.Unstructured, error) {
		o, err := read(kind, ns, name)
		if err != nil {
			return nil, err
		}
		refs := o.GetOwnerReferences()
		if o.GetLabels()[catalog.OwnerLabel] != catalog.Owner || len(refs) != 1 || refs[0].Kind != "RoleBinding" || refs[0].UID == "" {
			return nil, fmt.Errorf("invalid owner of %s/%s", ns, name)
		}
		return o, nil
	}
	var pending string
	err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 75*time.Second, true, func(ctx context.Context) (bool, error) {
		for _, tenant := range []string{"alice", "bob"} {
			system := "user-system-" + tenant
			for _, entry := range [][3]string{
				{"Server", "os-gateway", "app-gateway-entry-mtls"}, {"Server", "os-protected", "infisical-vault"},
				{"AuthorizationPolicy", "user-space-" + tenant, "files-frontend-entry"}, {"AuthorizationPolicy", system, "activation-login"},
				{"AuthorizationPolicy", "user-space-" + tenant, "bfl-api-user-info"}, {"AuthorizationPolicy", "os-framework", "bfl-list-" + tenant},
				{"MeshTLSAuthentication", "os-protected", "infisical-" + tenant},
				{"HTTPRoute", system, "activation-provider"},
				{"HTTPRoute", system, "activation-vault-preflight"}, {"AuthorizationPolicy", system, "activation-vault-preflight"},
			} {
				pending = strings.Join(entry[:], "/")
				o, err := check(entry[0], entry[1], entry[2])
				if apierrors.IsNotFound(err) {
					return false, nil
				}
				if err != nil {
					return false, err
				}
				if entry[2] == "activation-login" {
					route, err := check("HTTPRoute", system, "activation-login")
					if err != nil {
						return false, client.IgnoreNotFound(err)
					}
					var matches []any
					for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
						matches = append(matches, map[string]any{"method": method, "path": map[string]any{"type": "Exact", "value": "/api/verify"}})
					}
					rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
					if !reflect.DeepEqual(rules, []any{map[string]any{"matches": matches}}) {
						return false, fmt.Errorf("incorrect gateway verification route in %s: %v", system, rules)
					}
					auth, err := check("MeshTLSAuthentication", system, "activation-login")
					if apierrors.IsNotFound(err) {
						return false, nil
					}
					if err != nil {
						return false, err
					}
					refs, _, _ := unstructured.NestedSlice(auth.Object, "spec", "identityRefs")
					if !reflect.DeepEqual(refs, []any{map[string]any{"kind": "ServiceAccount", "name": "app-gateway-proxy", "namespace": "os-gateway"}}) {
						return false, fmt.Errorf("incorrect gateway identity for %s", system)
					}
				}
				if entry[2] == "activation-provider" {
					pathType := "PathPrefix"
					if tenant == "bob" {
						pathType = "Exact"
					}
					rules, _, _ := unstructured.NestedSlice(o.Object, "spec", "rules")
					want := []any{map[string]any{"matches": []any{map[string]any{"path": map[string]any{"type": pathType, "value": "/"}}}}}
					if !reflect.DeepEqual(rules, want) {
						return false, fmt.Errorf("unexpected Provider route in %s: %v", system, rules)
					}
					for _, kind := range []string{"AuthorizationPolicy", "MeshTLSAuthentication"} {
						_, err := check(kind, system, entry[2])
						if tenant == "bob" {
							if !apierrors.IsNotFound(err) {
								return false, fmt.Errorf("expected no %s on strict Provider root, got %v", kind, err)
							}
						} else if err != nil {
							return false, client.IgnoreNotFound(err)
						}
					}
				}
				if entry[0] == "MeshTLSAuthentication" {
					refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "identityRefs")
					if len(refs) != 1 || refs[0].(map[string]any)["namespace"] != system {
						return false, fmt.Errorf("wrong tenant identity in %s", pending)
					}
				}
			}
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("waiting for release mesh %s: %v", pending, err)
	}
}
