package main

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/access"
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
	if _, err := envtest.InstallCRDs(cfg, envtest.CRDInstallOptions{Paths: []string{crd, "../../../app-gateway/.olares/config/cluster/deploy/access-crds.yaml"}, ErrorIfPathMissing: true}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"os-framework", "os-gateway", "os-protected", "user-space-bob", "user-system-alice", "user-system-bob"} {
		err := c.Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name}})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		}
	}
	installFixtureAccessAPI(t, ctx, c)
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
		system, space := "user-system-"+tenant, "user-space-"+tenant
		for _, id := range [][2]string{{system, "bytetrade-sys-ops"}, {space, "bfl-wizard"}, {space, "system-frontend"}} {
			if err := c.Create(ctx, &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: id[1], Namespace: id[0]}}); err != nil && !apierrors.IsAlreadyExists(err) {
				t.Fatal(err)
			}
		}
		for _, src := range [][2]string{{"wizard", "bfl-wizard"}, {"olares-app-deployment", "system-frontend"}} {
			createSource(t, ctx, c, space, src[0], src[1], map[string]string{"app": src[0]})
		}
		if tenant == "alice" {
			if err := c.Create(ctx, &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "app-gateway-proxy", Namespace: "os-gateway"}}); err != nil {
				t.Fatal(err)
			}
			createSource(t, ctx, c, "os-gateway", "generated-proxy", "app-gateway-proxy", map[string]string{"gateway.envoyproxy.io/owning-gateway-name": "app-gateway", "gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway"})
		}
		for _, svc := range []struct {
			name string
			port int32
		}{{"authelia-backend", 9091}, {"vault-server", 3000}} {
			if err := c.Create(ctx, &core.Service{ObjectMeta: meta.ObjectMeta{Name: svc.name, Namespace: system}, Spec: core.ServiceSpec{Selector: map[string]string{"app": "systemserver"}, Ports: []core.ServicePort{{Port: svc.port}}}}); err != nil {
				t.Fatal(err)
			}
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
					Spec: core.PodSpec{ServiceAccountName: "bytetrade-sys-ops", Containers: []core.Container{{Name: "system-server", Image: "fixture", Command: command, Ports: []core.ContainerPort{{Name: "bfl-proxy", ContainerPort: 3000}, {Name: "auth-proxy", ContainerPort: 9091}}}}}},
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
	verifySystemRevocation(t, ctx, c, false)

}

func createSource(t *testing.T, ctx context.Context, c client.Client, ns, name, sa string, labels map[string]string) {
	t.Helper()
	d := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns, Labels: labels}, Spec: apps.DeploymentSpec{Selector: &meta.LabelSelector{MatchLabels: labels}, Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: labels}, Spec: core.PodSpec{ServiceAccountName: sa, Containers: []core.Container{{Name: "fixture", Image: "fixture"}}}}}}
	if err := c.Create(ctx, d); err != nil {
		t.Fatal(err)
	}
}

func installFixtureAccessAPI(t *testing.T, ctx context.Context, c client.Client) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(access.CatalogAdmissionHandler))
	t.Cleanup(srv.Close)
	cert, err := x509.ParseCertificate(srv.TLS.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"access-rbac.yaml", "access-admission-policies.yaml"} {
		data, err := os.ReadFile("../../../app-gateway/.olares/config/cluster/deploy/" + file)
		if err != nil {
			t.Fatal(err)
		}
		d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(string(data)), 4096)
		for {
			var o unstructured.Unstructured
			err := d.Decode(&o)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(o.Object) == 0 {
				continue
			}
			if o.GetKind() == "ValidatingWebhookConfiguration" {
				hook := o.Object["webhooks"].([]any)[0].(map[string]any)
				hook["clientConfig"] = map[string]any{"url": srv.URL, "caBundle": base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))}
			}
			if err := c.Create(ctx, &o); err != nil {
				t.Fatalf("%s/%s: %v", o.GetKind(), o.GetName(), err)
			}
		}
	}
}

func verifySystemRevocation(t *testing.T, ctx context.Context, c client.Client, direct bool) {
	t.Helper()
	var ns core.Namespace
	nsName := "user-system-alice"
	if direct {
		nsName = "user-space-alice"
	}
	if err := c.Get(ctx, client.ObjectKey{Name: nsName}, &ns); err != nil {
		t.Fatal(err)
	}
	grant := &unstructured.Unstructured{}
	grant.SetGroupVersionKind(schema.GroupVersionKind{Group: "access.olares.io", Version: "v1alpha1", Kind: "AppAccessPolicy"})
	name := "system-" + string(ns.UID) + ".activation-vault.bfl-wizard"
	key := client.ObjectKey{Namespace: "os-app-access", Name: name}
	// The status writer can race revocation; retry only optimistic conflicts.
	if err := wait.PollUntilContextTimeout(ctx, 100*time.Millisecond, 5*time.Second, true, func(ctx context.Context) (bool, error) {
		if err := c.Get(ctx, key, grant); err != nil {
			return false, err
		}
		if err := unstructured.SetNestedField(grant.Object, "Revoked", "spec", "desiredState"); err != nil {
			return false, err
		}
		err := c.Update(ctx, grant)
		if apierrors.IsConflict(err) {
			return false, nil
		}
		return err == nil, err
	}); err != nil {
		t.Fatal(err)
	}
	getIdentity := func(ctx context.Context, tenant string) ([]any, error) {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "MeshTLSAuthentication"})
		key := client.ObjectKey{Namespace: "user-system-" + tenant, Name: "activation-vault"}
		if direct {
			key = client.ObjectKey{Namespace: "os-framework", Name: "vault-rpc-" + tenant}
		}
		if err := c.Get(ctx, key, u); err != nil {
			return nil, err
		}
		refs, _, err := unstructured.NestedSlice(u.Object, "spec", "identityRefs")
		return refs, err
	}
	if err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 20*time.Second, true, func(ctx context.Context) (bool, error) {
		refs, err := getIdentity(ctx, "alice")
		if err != nil {
			return false, err
		}
		if !reflect.DeepEqual(refs, []any{map[string]any{"kind": "ServiceAccount", "name": "system-frontend", "namespace": "user-space-alice"}}) {
			return false, nil
		}
		if err := c.Get(ctx, key, grant); err != nil {
			return false, err
		}
		cs, _, _ := unstructured.NestedSlice(grant.Object, "status", "conditions")
		return len(cs) == 1 && cs[0].(map[string]any)["reason"] == "Revoked", nil
	}); err != nil {
		t.Fatal(err)
	}
	refs, err := getIdentity(ctx, "bob")
	if err != nil || !reflect.DeepEqual(refs, []any{map[string]any{"kind": "ServiceAccount", "name": "bfl-wizard", "namespace": "user-space-bob"}, map[string]any{"kind": "ServiceAccount", "name": "system-frontend", "namespace": "user-space-bob"}}) {
		t.Fatalf("other tenant changed after revocation: %v %v", refs, err)
	}
	if err := unstructured.SetNestedField(grant.Object, "Active", "spec", "desiredState"); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, grant); !apierrors.IsInvalid(err) && !apierrors.IsForbidden(err) {
		t.Fatalf("reactivated terminal system grant: %v", err)
	}
}

// The second controller process uses the native release catalog and the same
// restricted ServiceAccount, real admission policies and per-tenant enrollments.
func verifyNativeActivation(t *testing.T, ctx context.Context, c client.Client) {
	t.Helper()
	const ns = "os-framework"
	for _, tenant := range []string{"alice", "bob"} {
		old := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Namespace: "user-system-" + tenant, Name: "system-server"}}
		if err := c.Delete(ctx, old); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct {
		name, service, account, portName string
		port                             int32
	}{
		{"authelia-backend", "authelia-entry-verify", "os-internal", "verify", 9092}, {"vault-server", "vault-server", "bfl-vault", "server", 3000},
	} {
		sa := &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: e.account}}
		if err := c.Create(ctx, sa); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatal(err)
		}
		labels := map[string]string{"app": e.name}
		d := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: e.name}, Spec: apps.DeploymentSpec{Selector: &meta.LabelSelector{MatchLabels: labels}, Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: labels}, Spec: core.PodSpec{ServiceAccountName: e.account, Containers: []core.Container{{Name: "fixture", Image: "fixture", Ports: []core.ContainerPort{{Name: e.portName, ContainerPort: e.port}}}}}}}}
		if err := c.Create(ctx, d); err != nil {
			t.Fatal(err)
		}
		svc := &core.Service{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: e.service}, Spec: core.ServiceSpec{Selector: labels, Ports: []core.ServicePort{{Name: e.portName, Port: e.port}}}}
		if err := c.Create(ctx, svc); err != nil {
			t.Fatal(err)
		}
	}
	var pending string
	if err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		for _, name := range []string{"authelia-entry-verify", "vault-preflight-alice", "vault-rpc-alice", "vault-rpc-bob", "vault-preflight-bob"} {
			pending = name
			o := &unstructured.Unstructured{}
			o.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "AuthorizationPolicy"})
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, o); err != nil {
				return false, client.IgnoreNotFound(err)
			}
		}
		return true, nil
	}); err != nil {
		t.Fatalf("native grant %s: %v", pending, err)
	}
	verifySystemRevocation(t, ctx, c, true)
	for _, tenant := range []string{"alice", "bob"} {
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "AuthorizationPolicy"})
		key := client.ObjectKey{Namespace: "os-protected", Name: "infisical-" + tenant}
		if err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 15*time.Second, true, func(ctx context.Context) (bool, error) {
			err := c.Get(ctx, key, o)
			return apierrors.IsNotFound(err), client.IgnoreNotFound(err)
		}); err != nil {
			t.Fatalf("retired Infisical caller grant %s: %v", tenant, err)
		}
	}
}
