package routecontrol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/util/jsonpath"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/stretchr/testify/require"
)

func TestEntryPatchLifecycle(t *testing.T) {
	ctx, gw := t.Context(), GatewayRef{}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).Build()
	r := &SharedRouteReconciler{observe: inspectRouteTraffic, Client: c}
	alice, bob := desktopEntrance(), desktopEntrance()
	bob.Namespace, bob.Annotations[gateway.AnnotationExtAuthUser] = "user-space-bob", "bob"
	for _, srr := range []*srrv1alpha1.SharedRouteRegistry{alice, bob} {
		require.NoError(t, reconcileEntryPatch(ctx, c, gw, client.ObjectKeyFromObject(srr), entryPatchSpec(gw, srr)))
	}
	key := client.ObjectKeyFromObject(alice)
	p := entryPatchObject(gw, key)
	read := func() {
		t.Helper()
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(p), p))
	}
	read()
	version := p.GetResourceVersion()
	spec := entryPatchSpec(gw, alice)
	require.NoError(t, reconcileEntryPatch(ctx, c, gw, key, spec))
	read()
	if version != p.GetResourceVersion() {
		t.Fatal("unchanged patch was rewritten")
	}
	p.Object["spec"] = map[string]any{}
	require.NoError(t, c.Update(ctx, p))
	require.NoError(t, reconcileEntryPatch(ctx, c, gw, key, spec))
	read()
	if !reflect.DeepEqual(p.Object["spec"], spec) {
		t.Fatal("patch drift was not repaired")
	}
	// The informer replays an orphan patch after a controller restart.
	if _, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(p), p); !apierrors.IsNotFound(err) {
		t.Fatalf("withdrawn entrance still has a patch: %v", err)
	}
	p = entryPatchObject(gw, client.ObjectKeyFromObject(bob))
	read()
	if !reflect.DeepEqual(p.Object["spec"], entryPatchSpec(gw, bob)) {
		t.Fatal("withdrawing Alice changed Bob's authorization")
	}
	p.SetAnnotations(nil)
	require.NoError(t, c.Update(ctx, p))
	if err := reconcileEntryPatch(ctx, c, gw, client.ObjectKeyFromObject(bob), nil); err == nil {
		t.Fatal("deleted a foreign patch")
	}
}

// Use the published control-plane version's translator. Keep both HTTPRoutes
// on the same HTTPS listener, as on a fresh multi-tenant installation.
func TestEntryPatchTranslation(t *testing.T) {
	egctl := os.Getenv("ENTRY_EGCTL")
	if egctl == "" {
		t.Skip("set ENTRY_EGCTL to the installed gateway version's egctl")
	}
	for _, mode := range []string{"both", "direct", "withdrawn", "stale"} {
		t.Run(mode, func(t *testing.T) {
			for owner, service := range translatedEntryChecks(t, egctl, mode) {
				path, _, _ := unstructured.NestedString(service, "pathOverride")
				headers, _, _ := unstructured.NestedSlice(service, "authorizationRequest", "headersToAdd")
				if owner == "alice" && (mode == "withdrawn" || mode == "stale") {
					if len(headers) != 0 || path != "/api/verify/tenants/alice" {
						t.Fatal("unbound request could reach the authorizer")
					}
				} else if path != AutheliaVerifyPath || !reflect.DeepEqual(headers, []any{map[string]any{"key": "X-BFL-USER", "value": owner}}) {
					t.Fatalf("wrong authorization request for %s: path=%q, headers=%v", owner, path, headers)
				}
			}
		})
	}
}

func translatedEntryChecks(t *testing.T, egctl, mode string) map[string]map[string]any {
	t.Helper()
	ctx, gw := t.Context(), GatewayRef{}
	base := bytes.Buffer{}
	write := func(buf *bytes.Buffer, obj any) {
		t.Helper()
		buf.WriteString("---\n")
		require.NoError(t, json.NewEncoder(buf).Encode(obj))
	}
	for _, file := range []string{"gatewayclass.yaml", "gateway.yaml", "envoyproxy.yaml", "l4-mtls-channel.yaml"} {
		raw, err := os.ReadFile("../../../../app-gateway/.olares/config/cluster/deploy/" + file)
		require.NoError(t, err)
		decoder := k8syaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
		for {
			var obj unstructured.Unstructured
			if err := decoder.Decode(&obj.Object); err == io.EOF {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			switch obj.GetKind() {
			case "GatewayClass", "Gateway", "EnvoyProxy", "ClientTrafficPolicy":
				write(&base, &obj)
			}
		}
	}
	_, material := entryProbeMaterial(t)
	for _, name := range []string{"olares-l4-agw-mtls", "app-gateway-tls"} {
		write(&base, &corev1.Secret{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"}, ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: defaultGatewayNS}, Type: corev1.SecretTypeTLS, Data: map[string][]byte{
			"tls.crt": material.Data["client.crt"], "tls.key": material.Data["client.key"], "ca.crt": material.Data["ca.crt"],
		}})
	}
	service := func(ns, name, ip string, port int32) {
		write(&base, &corev1.Service{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}, ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec: corev1.ServiceSpec{ClusterIP: ip, Ports: []corev1.ServicePort{{Port: port, Protocol: corev1.ProtocolTCP}}}})
	}
	for _, ns := range []string{defaultGatewayNS, "os-framework", "user-system-alice", "user-system-bob", "user-space-alice", "user-space-bob"} {
		write(&base, &corev1.Namespace{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"}, ObjectMeta: metav1.ObjectMeta{Name: ns}})
	}
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).Build()
	if mode == "direct" {
		service("os-framework", AutheliaBackendServiceName, "10.96.1.15", AutheliaBackendPort)
	}
	for i, owner := range []string{"alice", "bob"} {
		if mode == "direct" {
			require.NoError(t, c.Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "user-space-" + owner, Name: "authelia-backend-svc"}, Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: "authelia-backend.os-framework.svc.cluster.local"}}))
		} else {
			service("user-system-"+owner, AutheliaBackendServiceName, []string{"10.96.1.10", "10.96.1.13"}[i], AutheliaBackendPort)
		}
		srr := desktopEntrance()
		srr.Namespace, srr.Annotations[gateway.AnnotationExtAuthUser] = "user-space-"+owner, owner
		srr.Spec.HostPatterns = []string{"desktop." + owner + ".example.org"}
		service(srr.Namespace, "desktop", []string{"10.96.1.11", "10.96.1.12"}[i], 80)
		if _, err := applyHTTPRoute(ctx, c, gw, srr, 80, false); err != nil {
			t.Fatal(err)
		}
		require.NoError(t, applyAutheliaReferenceGrant(ctx, c, srr))
		route := l4AuthzRoute(srr)
		route.SetName(httpRouteName(srr))
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(route), route))
		grant := &unstructured.Unstructured{}
		grant.SetGroupVersionKind(referenceGrantGVK)
		authNS, err := entryAuthNamespace(ctx, c, srr)
		require.NoError(t, err)
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: authNS, Name: autheliaReferenceGrantName(srr)}, grant))
		write(&base, route)
		write(&base, grant)
		write(&base, desiredApplicationExtAuthSecurityPolicy(srr, authNS))
		patch := entryPatchObject(gw, client.ObjectKeyFromObject(srr))
		if owner == "alice" {
			switch mode {
			case "withdrawn":
				continue
			case "stale":
				srr.Annotations[gateway.AnnotationExtAuthUser] = "bob"
			}
		}
		patch.Object["spec"] = entryPatchSpec(gw, srr)
		write(&base, patch)
	}
	cmd := exec.CommandContext(ctx, egctl, "x", "translate", "--from", "gateway-api", "--to", "xds", "--type", "listener", "-o", "json", "-f", "-")
	cmd.Stdin = &base
	out, err := cmd.Output()
	if err != nil {
		if failure, ok := err.(*exec.ExitError); ok {
			t.Fatalf("egctl translation failed: %.320s", failure.Stderr)
		}
		t.Fatal(err)
	}
	var dump map[string]any
	require.NoError(t, json.Unmarshal(out, &dump))
	listeners, _, _ := unstructured.NestedSlice(dump, "xds", "os-gateway/app-gateway", "dynamicListeners")

	checks := map[string]map[string]any{}
	for _, owner := range []string{"alice", "bob"} {
		name := "envoy.filters.http.ext_authz/securitypolicy/user-space-" + owner + "/sys-desktop-extauth"
		query := jsonpath.New("entry-check").AllowMissingKeys(true)
		require.NoError(t, query.Parse(fmt.Sprintf(`{..httpFilters[?(@.name=="%s")].typedConfig.httpService}`, name)))
		for _, item := range listeners {
			listener, _, _ := unstructured.NestedMap(item.(map[string]any), "activeState", "listener")
			matches, err := query.FindResults(listener)
			require.NoError(t, err)
			for _, group := range matches {
				for _, match := range group {
					if listener["name"] != "os-gateway/app-gateway/l4-mtls" {
						t.Fatal("protected filter on another listener")
					}
					checks[owner] = match.Interface().(map[string]any)
				}
			}
		}
		if checks[owner] == nil {
			t.Fatalf("missing authorization filter for %s", owner)
		}
	}
	return checks
}
