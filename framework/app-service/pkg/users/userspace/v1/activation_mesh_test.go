package userspace

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestActivationRouteReady(t *testing.T) {
	const space = "user-space-alice"
	const name = "bfl-api-frontend-apps"
	const gateway = "gateway.networking.k8s.io"
	const policy = "policy.linkerd.io"
	check := activationRoute{space, name, "bfl-api", name, []string{space + "/system-frontend"}}
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"ready", true},
		{"missing grant", false},
		{"wrong target", false},
		{"wrong tenant", false},
		{"stale route", false},
		{"wrong parent", false},
		{"wrong controller", false},
		{"wildcard identity", false},
		{"deleted route", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := map[string]any{
				"controllerName": "linkerd.io/policy-controller",
				"parentRef":      map[string]any{"group": policy, "kind": "Server", "name": "bfl-api"},
				"conditions":     []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(2)}},
			}
			route := activationObject(gateway+"/v1", "HTTPRoute", space, name)
			route.SetGeneration(2)
			route.Object["status"] = map[string]any{"parents": []any{parent}}
			grant := activationObject(policy+"/v1alpha1", "AuthorizationPolicy", space, name)
			target := map[string]any{"group": gateway, "kind": "HTTPRoute", "name": name}
			grant.Object["spec"] = map[string]any{
				"targetRef":                  target,
				"requiredAuthenticationRefs": []any{map[string]any{"group": policy, "kind": "MeshTLSAuthentication", "name": name}},
			}
			auth := activationObject(policy+"/v1alpha1", "MeshTLSAuthentication", space, name)
			identity := map[string]any{"kind": "ServiceAccount", "name": "system-frontend", "namespace": space}
			spec := map[string]any{"identityRefs": []any{identity}}
			auth.Object["spec"] = spec
			objects := []client.Object{route, auth}
			if tc.name != "missing grant" {
				objects = append(objects, grant)
			}
			switch tc.name {
			case "wrong target":
				target["name"] = "another-route"
			case "wrong tenant":
				identity["namespace"] = "user-space-bob"
			case "stale route":
				route.SetGeneration(3)
			case "wrong parent":
				parent["parentRef"].(map[string]any)["name"] = "other-server"
			case "wrong controller":
				parent["controllerName"] = "gateway.example.com/controller"
			case "wildcard identity":
				spec["identities"] = []any{"*.serviceaccount.identity.os-mesh.cluster.local"}
			case "deleted route":
				now := metav1.Now()
				route.SetDeletionTimestamp(&now)
				route.SetFinalizers([]string{"test.example.com/keep"})
			}
			reader := fake.NewClientBuilder().WithObjects(objects...).Build()
			ok, err := activationRouteReady(context.Background(), reader, check)
			if err != nil || ok != tc.want {
				t.Fatalf("activationRouteReady() = %t, %v; want %t", ok, err, tc.want)
			}
		})
	}
}

func TestActivationPodReady(t *testing.T) {
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"linkerd.io/control-plane-ns": "os-mesh"}},
		Spec:       corev1.PodSpec{ServiceAccountName: "system-frontend"},
		Status: corev1.PodStatus{
			Conditions:            []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			InitContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}},
		},
	}
	if !activationPodReady(pod, "system-frontend") || activationPodReady(pod, "bfl-wizard") {
		t.Fatal("native sidecar readiness did not require the expected identity")
	}
	pod.Status.Conditions[0].Status = corev1.ConditionFalse
	if activationPodReady(pod, "system-frontend") {
		t.Fatal("proxy readiness alone must not mark the workload ready")
	}
	pod.Status.Conditions[0].Status = corev1.ConditionTrue
	pod.Status.InitContainerStatuses = nil
	if activationPodReady(pod, "system-frontend") {
		t.Fatal("workload readiness alone must not mark the proxy ready")
	}
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}
	if !activationPodReady(pod, "system-frontend") {
		t.Fatal("regular sidecar is ready")
	}
	now := metav1.Now()
	pod.DeletionTimestamp = &now
	if activationPodReady(pod, "system-frontend") {
		t.Fatal("terminating pod must not satisfy readiness")
	}
}

func TestActivationMeshSupportsCompatibilityProfile(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	creator := NewCreator(fake.NewClientBuilder().WithScheme(scheme).Build(), nil, "alice")
	if err := creator.waitForActivationMesh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := creator.waitForAppServiceAppList(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestWaitForAppServiceAppList(t *testing.T) {
	const namespace, tenant, system = "os-framework", "alice", "user-system-alice"
	const gateway, policyAPI = "gateway.networking.k8s.io", "policy.linkerd.io"
	const routeName = "bfl-list-alice"
	for _, tc := range []struct {
		name    string
		pending string
	}{
		{name: "supplemental before tenant pods exist"},
		{name: "existing Helm peer"},
		{name: "other Helm peer", pending: "App Service proxy ingress"},
		{name: "missing ingress", pending: "App Service proxy ingress"},
		{name: "stale namespace UID", pending: "App Service proxy ingress"},
		{name: "direct app port", pending: "App Service proxy ingress"},
		{name: "foreign route", pending: "Linkerd route"},
		{name: "wrong identity", pending: "Linkerd route"},
		{name: "stale route generation", pending: "Linkerd route"},
		{name: "unrestricted Server", pending: "App Service API Server"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := activationObject(policyAPI+"/v1beta3", "Server", namespace, "app-service-api")
			server.Object["spec"] = map[string]any{
				"port": int64(6755), "proxyProtocol": "HTTP/1", "accessPolicy": "deny",
				"podSelector": map[string]any{"matchLabels": map[string]any{
					"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required",
				}},
			}
			route := activationObject(gateway+"/v1", "HTTPRoute", namespace, routeName)
			route.SetGeneration(2)
			setAppListRouteSpec(route, tenant)
			condition := map[string]any{"type": "Accepted", "status": "True"}
			route.Object["status"] = map[string]any{"parents": []any{map[string]any{
				"controllerName": "linkerd.io/policy-controller",
				"parentRef":      map[string]any{"group": policyAPI, "kind": "Server", "name": "app-service-api"},
				"conditions":     []any{condition},
			}}}
			grant := activationObject(policyAPI+"/v1alpha1", "AuthorizationPolicy", namespace, routeName)
			grant.Object["spec"] = map[string]any{
				"targetRef":                  map[string]any{"group": gateway, "kind": "HTTPRoute", "name": routeName},
				"requiredAuthenticationRefs": []any{map[string]any{"group": policyAPI, "kind": "MeshTLSAuthentication", "name": routeName}},
			}
			identity := map[string]any{"kind": "ServiceAccount", "name": "bytetrade-sys-ops", "namespace": system}
			auth := activationObject(policyAPI+"/v1alpha1", "MeshTLSAuthentication", namespace, routeName)
			auth.Object["spec"] = map[string]any{"identityRefs": []any{identity}}
			owner := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
				Name: system, UID: "current-uid", Labels: map[string]string{
					security.NamespaceTypeLabel: security.Internal, security.NamespaceOwnerLabel: tenant,
				},
			}}
			policy := security.TenantSystemServerAppServiceIngress(tenant, owner)
			switch tc.name {
			case "existing Helm peer", "other Helm peer":
				policy.Name = security.SystemServerAppServiceIngressName
				policy.OwnerReferences, policy.Labels = nil, nil
				policy.Annotations = map[string]string{"meta.helm.sh/release-name": namespace, "meta.helm.sh/release-namespace": namespace}
				peer := policy.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels
				delete(peer, security.NamespaceTypeLabel)
				delete(peer, security.NamespaceOwnerLabel)
				if tc.name == "other Helm peer" {
					peer["kubernetes.io/metadata.name"] = "user-system-bob"
				}
			case "stale namespace UID":
				policy.OwnerReferences[0].UID = "old-uid"
			case "direct app port":
				port := intstr.FromInt32(6755)
				policy.Spec.Ingress[0].Ports[0].Port = &port
			case "foreign route":
				setAppListRouteSpec(route, "bob")
			case "wrong identity":
				identity["namespace"] = "user-system-bob"
			case "stale route generation":
				condition["observedGeneration"] = int64(1)
			case "unrestricted Server":
				server.Object["spec"].(map[string]any)["accessPolicy"] = "all-authenticated"
			}
			objects := []client.Object{server, route, grant, auth, owner}
			if tc.name != "missing ingress" {
				objects = append(objects, &policy)
			}
			scheme := runtime.NewScheme()
			for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, netv1.AddToScheme} {
				if err := add(scheme); err != nil {
					t.Fatal(err)
				}
			}
			reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
			ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
			defer cancel()
			err := NewCreator(reader, nil, tenant).waitForAppServiceAppList(ctx)
			if tc.pending == "" {
				if err != nil {
					t.Fatalf("verified tenant transport did not release provisioning: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrTenantActivationPending) || !strings.Contains(err.Error(), tc.pending) {
				t.Fatalf("waitForAppServiceAppList() = %v, want retriable %s", err, tc.pending)
			}
		})
	}
}

func setAppListRouteSpec(route *unstructured.Unstructured, tenant string) {
	route.Object["spec"] = map[string]any{
		"parentRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "app-service-api"}},
		"rules": []any{map[string]any{"matches": []any{map[string]any{
			"method": "GET", "path": map[string]any{"type": "Exact", "value": "/app-service/v1/user-apps/" + tenant},
		}}}},
	}
}

func activationObject(apiVersion, kind, namespace, name string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(apiVersion)
	obj.SetKind(kind)
	obj.SetNamespace(namespace)
	obj.SetName(name)
	return obj
}

func TestActivationMeshWaitsForAllTenantWorkloads(t *testing.T) {
	const space, system = "user-space-alice", "user-system-alice"
	const gateway, policy = "gateway.networking.k8s.io", "policy.linkerd.io"
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	objects := []client.Object{&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: "os-framework", Name: "prepare-tenant-activation-mesh"},
	}}
	for _, item := range []struct {
		ns, name, parent, grant string
		accounts                []string
	}{
		{space, "bfl-api-frontend-apps", "bfl-api", "bfl-api-frontend-apps", []string{space + "/system-frontend", space + "/bfl-wizard", system + "/bytetrade-sys-ops"}},
		{system, "activation-password", "systemserver-existing-28080", "activation-password", []string{space + "/bytetrade-controller"}},
		{system, "activation-vault", "systemserver-existing-3000", "activation-vault", []string{space + "/bfl-wizard", space + "/system-frontend"}},
		{system, "activation-vault-preflight", "systemserver-existing-3000", "activation-vault-preflight", []string{space + "/bfl-wizard"}},
		{"os-framework", "bfl-list-alice", "app-service-api", "bfl-list-alice", []string{system + "/bytetrade-sys-ops"}},
		{"os-framework", "vault-public-rpc", "vault-public-rpc", "vault-rpc-alice", []string{system + "/bytetrade-sys-ops"}},
	} {
		route := activationObject(gateway+"/v1", "HTTPRoute", item.ns, item.name)
		route.SetGeneration(1)
		if item.name == "bfl-list-alice" {
			setAppListRouteSpec(route, "alice")
		}
		route.Object["status"] = map[string]any{"parents": []any{map[string]any{
			"controllerName": "linkerd.io/policy-controller",
			"parentRef":      map[string]any{"group": policy, "kind": "Server", "name": item.parent},
			"conditions":     []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": int64(1)}},
		}}}
		grant := activationObject(policy+"/v1alpha1", "AuthorizationPolicy", item.ns, item.grant)
		grant.Object["spec"] = map[string]any{
			"targetRef":                  map[string]any{"group": gateway, "kind": "HTTPRoute", "name": item.name},
			"requiredAuthenticationRefs": []any{map[string]any{"group": policy, "kind": "MeshTLSAuthentication", "name": item.grant}},
		}
		auth := activationObject(policy+"/v1alpha1", "MeshTLSAuthentication", item.ns, item.grant)
		var identities []any
		for _, identity := range item.accounts {
			namespace, name, _ := strings.Cut(identity, "/")
			identities = append(identities, map[string]any{"kind": "ServiceAccount", "name": name, "namespace": namespace})
		}
		auth.Object["spec"] = map[string]any{"identityRefs": identities}
		objects = append(objects, route, grant, auth)
	}

	for _, item := range []struct{ ns, label, workload, account string }{
		{space, "tier", "bfl", "bytetrade-controller"},
		{space, "app", "olares-app", "system-frontend"},
		{system, "app", "systemserver", "bytetrade-sys-ops"},
		{"user-space-bob", "app", "wizard", "bfl-wizard"},
	} {
		objects = append(objects, readyMeshPod(item.ns, item.label, item.workload, item.account))
	}
	withoutWizard := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := NewCreator(withoutWizard, nil, "alice").waitForActivationMesh(ctx); !errors.Is(err, ErrTenantActivationPending) ||
		!strings.Contains(err.Error(), space+"/wizard") {
		t.Fatalf("another tenant's wizard must not release activation: %v", err)
	}

	objects = append(objects, readyMeshPod(space, "app", "wizard", "bfl-wizard"))
	withWizard := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	ctx, cancelReady := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelReady()
	if err := NewCreator(withWizard, nil, "alice").waitForActivationMesh(ctx); err != nil {
		t.Fatalf("completed mesh rollout did not release activation: %v", err)
	}
	preflight := activationObject(policy+"/v1alpha1", "AuthorizationPolicy", system, "activation-vault-preflight")
	if err := withWizard.Delete(ctx, preflight); err != nil {
		t.Fatal(err)
	}
	pending, cancelPending := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelPending()
	if err := NewCreator(withWizard, nil, "alice").waitForActivationMesh(pending); !errors.Is(err, ErrTenantActivationPending) ||
		!strings.Contains(err.Error(), system+"/activation-vault-preflight") {
		t.Fatalf("Wizard without a Vault preflight grant passed readiness: %v", err)
	}
}

func readyMeshPod(namespace, label, workload, account string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: workload + "-0", Labels: map[string]string{
			label: workload, "linkerd.io/control-plane-ns": "os-mesh",
		}},
		Spec: corev1.PodSpec{ServiceAccountName: account},
		Status: corev1.PodStatus{
			Conditions:        []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{Name: "linkerd-proxy", Ready: true}},
		},
	}
}
