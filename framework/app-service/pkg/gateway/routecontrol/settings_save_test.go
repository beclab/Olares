package routecontrol

import (
	"context"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

func settingsEntranceFixture() *srrv1alpha1.SharedRouteRegistry {
	return &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Name: settingsSaveEntrance, Namespace: "user-space-alice", UID: "settings-route",
			Labels:      map[string]string{ManagedByLabel: ManagedByValue, InstanceLabel: "olares-app", "gateway.olares.io/appid": "olares-app", "gateway.olares.io/entrance": "settings"},
			Annotations: map[string]string{gateway.AnnotationExtAuthUser: "alice"},
			OwnerReferences: []metav1.OwnerReference{{
				Kind: "Application", APIVersion: "app.bytetrade.io/v1alpha1", Name: "user-space-alice-olares-app", Controller: ptr.To(true), UID: "olares-app",
			}},
		},
		Spec: srrv1alpha1.SharedRouteRegistrySpec{
			EntranceClass: srrv1alpha1.EntranceClassApplication,
			HostPatterns:  []string{"settings.alice.example.org"},
			Upstream:      srrv1alpha1.UpstreamRef{ServiceName: "settings-service", Port: 80},
		},
	}
}

func TestSettingsSaveRoutesOnlyAuthenticatedPlatformEntrance(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		change  func(*srrv1alpha1.SharedRouteRegistry)
		gw      GatewayRef
		ready   bool
		reserve bool
	}{
		{name: "ready", ready: true, reserve: true},
		{name: "fail closed until backend ready", reserve: true},
		{name: "public entrance", change: func(s *srrv1alpha1.SharedRouteRegistry) {
			s.Annotations[gateway.AnnotationAuthMode] = gateway.AuthModeNone
		}, ready: true},
		{name: "another namespace", change: func(s *srrv1alpha1.SharedRouteRegistry) { s.Namespace = "user-space-bob" }, ready: true},
		{name: "unrelated application", change: func(s *srrv1alpha1.SharedRouteRegistry) { s.OwnerReferences = nil }, ready: true},
		{name: "other gateway", gw: GatewayRef{GatewayName: "app-access-internal"}, ready: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srr := settingsEntranceFixture()
			if tc.change != nil {
				tc.change(srr)
			}
			c := fake.NewClientBuilder().WithScheme(testScheme(t)).Build()
			name, err := applyHTTPRoute(ctx, c, tc.gw, srr, 80, tc.ready)
			if err != nil {
				t.Fatal(err)
			}
			route := &unstructured.Unstructured{}
			route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
			if err := c.Get(ctx, client.ObjectKey{Namespace: srr.Namespace, Name: name}, route); err != nil {
				t.Fatal(err)
			}
			rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
			if !tc.reserve {
				if len(rules) != 1 {
					t.Fatalf("unrelated entrance has Settings save route: %v", rules)
				}
				return
			}
			if len(rules) != 2 || !reflect.DeepEqual(mustHTTPRouteParentSections(t, route), []string{l4MTLSGatewaySectN}) {
				t.Fatalf("Settings save route is not restricted to the authenticated Entry")
			}
			save := rules[0].(map[string]any)
			match := map[string]any{"method": "PUT", "path": map[string]any{"type": "Exact", "value": settingsSavePath}}
			if !reflect.DeepEqual(save["matches"], []any{match}) {
				t.Fatalf("incorrect Settings match: %v", save["matches"])
			}
			if !tc.ready {
				if _, ok := save["backendRefs"]; ok {
					t.Fatalf("unready Settings write is forwarded: %v", save)
				}
				return
			}
			backend := save["backendRefs"].([]any)[0].(map[string]any)
			if backend["name"] != settingsSaveService || backend["namespace"] != settingsSaveNamespace || backend["port"] != int64(settingsSavePort) {
				t.Fatalf("wrong Settings backend: %v", backend)
			}
			filters := save["filters"].([]any)
			rewrite, _, _ := unstructured.NestedString(filters[1].(map[string]any), "urlRewrite", "path", "replaceFullPath")
			if rewrite != settingsSaveBackendPath {
				t.Fatalf("wrong Settings rewrite: %v", rewrite)
			}
			fallback := rules[1].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)
			if fallback["name"] != "settings-service" || fallback["port"] != int64(80) {
				t.Fatalf("Settings reads and other requests must keep their original backend: %v", fallback)
			}
		})
	}
}

func TestSettingsSaveReferenceGrantLifecycle(t *testing.T) {
	ctx := context.Background()
	c := fake.NewClientBuilder().WithScheme(testScheme(t)).Build()
	key := client.ObjectKeyFromObject(settingsEntranceFixture())
	if err := reconcileSettingsSaveGrant(ctx, c, key, true); err != nil {
		t.Fatal(err)
	}
	grant := &unstructured.Unstructured{}
	grant.SetGroupVersionKind(referenceGrantGVK)
	name := client.ObjectKey{Namespace: settingsSaveNamespace, Name: "allow-settings-save-" + transportLabels(key)[routeTransportLabel]}
	if err := c.Get(ctx, name, grant); err != nil {
		t.Fatal(err)
	}
	from, _, _ := unstructured.NestedSlice(grant.Object, "spec", "from")
	to, _, _ := unstructured.NestedSlice(grant.Object, "spec", "to")
	if !reflect.DeepEqual(from, []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "namespace": key.Namespace}}) ||
		!reflect.DeepEqual(to, []any{map[string]any{"group": "", "kind": "Service", "name": settingsSaveService}}) {
		t.Fatalf("unexpected Settings ReferenceGrant: %v %v", from, to)
	}
	if err := unstructured.SetNestedField(grant.Object, []any{map[string]any{"group": "", "kind": "Service", "name": "app-service"}}, "spec", "to"); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, grant); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSettingsSaveGrant(ctx, c, key, true); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, name, grant); err != nil {
		t.Fatal(err)
	}
	restored, _, _ := unstructured.NestedSlice(grant.Object, "spec", "to")
	if !reflect.DeepEqual(restored, to) {
		t.Fatalf("owned ReferenceGrant drift was not corrected: %v", restored)
	}
	ownerLabels := grant.GetLabels()
	grant.SetLabels(map[string]string{"owner": "foreign"})
	if err := c.Update(ctx, grant); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSettingsSaveGrant(ctx, c, key, false); err == nil {
		t.Fatal("reconciler removed a foreign ReferenceGrant")
	}
	if err := c.Get(ctx, name, grant); err != nil {
		t.Fatal(err)
	}
	grant.SetLabels(ownerLabels)
	if err := c.Update(ctx, grant); err != nil {
		t.Fatal(err)
	}
	if err := reconcileSettingsSaveGrant(ctx, c, key, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, name, grant); !apierrors.IsNotFound(err) {
		t.Fatalf("Settings grant survived withdrawal: %v", err)
	}
}

func TestSettingsSaveOnlyUsesExactAcceptedBackend(t *testing.T) {
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: settingsSaveNamespace, Name: settingsSaveService, UID: "settings-service"},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.32.0.10",
			Selector: map[string]string{"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required"},
			Ports:    []corev1.ServicePort{{Name: "http", Port: 6755, TargetPort: intstr.FromInt32(6755), Protocol: corev1.ProtocolTCP, AppProtocol: ptr.To("http")}},
		},
	}
	slice := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: settingsSaveNamespace, Name: "settings-1",
			Labels:          map[string]string{discoveryv1.LabelServiceName: svc.Name},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Service", Name: svc.Name, UID: svc.UID, Controller: ptr.To(true)}},
		},
		Ports:     []discoveryv1.EndpointPort{{Name: ptr.To("http"), Port: ptr.To(int32(6755)), Protocol: ptr.To(corev1.ProtocolTCP)}},
		Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.33.0.4"}, Conditions: discoveryv1.EndpointConditions{Ready: ptr.To(true)}}},
	}
	for _, tc := range []struct {
		name   string
		change func(*corev1.Service)
		err    bool
	}{
		{name: "policy absent"},
		{name: "non-strict backend", change: func(s *corev1.Service) { delete(s.Spec.Selector, "traffic.olares.io/app-service-api-mtls") }, err: true},
		{name: "unexpected targetPort", change: func(s *corev1.Service) { s.Spec.Ports[0].TargetPort = intstr.FromInt32(8444) }, err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := svc.DeepCopy()
			if tc.change != nil {
				tc.change(service)
			}
			c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(service).Build()
			got, err := readySettingsSaveBackend(context.Background(), c)
			if got != nil || (err != nil) != tc.err {
				t.Fatalf("unsafe backend readiness = %v, error = %v", got, err)
			}
		})
	}
	for _, tc := range []struct {
		name     string
		method   string
		observed int64
		ready    bool
	}{
		{name: "Linkerd omits generation", method: "PUT", ready: true},
		{name: "current generation", method: "PUT", observed: 2, ready: true},
		{name: "stale generation", method: "PUT", observed: 1},
		{name: "different method", method: "GET", ready: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			condition := map[string]any{"type": "Accepted", "status": "True"}
			if tc.observed != 0 {
				condition["observedGeneration"] = tc.observed
			}
			route := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
				"metadata": map[string]any{"name": settingsSavePolicy, "namespace": settingsSaveNamespace, "generation": int64(2)},
				"spec": map[string]any{"rules": []any{map[string]any{"matches": []any{map[string]any{
					"method": tc.method, "path": map[string]any{"type": "Exact", "value": settingsSaveBackendPath},
				}}}}},
				"status": map[string]any{"parents": []any{map[string]any{
					"controllerName": "linkerd.io/policy-controller",
					"parentRef":      map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "app-service-api", "namespace": settingsSaveNamespace},
					"conditions":     []any{condition},
				}}},
			}}
			c := fake.NewClientBuilder().WithScheme(testScheme(t)).WithObjects(svc, slice, route).Build()
			got, err := readySettingsSaveBackend(context.Background(), c)
			if err != nil || (got != nil) != tc.ready {
				t.Fatalf("backend readiness = %v, error = %v, want ready %v", got, err, tc.ready)
			}
		})
	}
}
