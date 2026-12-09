package systemcomponents

import (
	"context"
	"errors"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestTenantAuthReadiness(t *testing.T) {
	deploy := func(ns, name string) *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Generation: 1},
			Status:     appsv1.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1},
		}
	}
	auth := deploy(NamespaceOsFramework, "authelia-backend")
	direct := auth.DeepCopy()
	direct.Spec.Template.Spec.Containers = []corev1.Container{{Name: "authelia", Env: []corev1.EnvVar{{Name: "OLARES_ENTRY_VERIFY", Value: "true"}}}}
	controller := deploy(NamespaceKubeSystem, "olares-traffic-policy-controller")
	retired := controller.DeepCopy()
	retired.Spec.Template.Annotations = map[string]string{catalog.TenantProxyAnnotation: "retired"}
	unready := retired.DeepCopy()
	unready.Status.ReadyReplicas = 0
	alice := deploy("user-system-alice", "system-server")
	bob := deploy("user-system-bob", "system-server")

	var gates []Component
	for _, c := range Default() {
		switch c.Name {
		case "authelia-backend", "system-server", "olares-traffic-policy-controller":
			gates = append(gates, c)
		}
	}
	for _, tc := range []struct {
		name      string
		workloads []client.Object
		failure   string
	}{
		{"fresh two tenants", []client.Object{direct, retired}, ""},
		{"unexpected tenant proxy", []client.Object{direct, retired, bob}, "user-system-bob/system-server: retired tenant proxy is still installed"},
		{"missing controller", []client.Object{direct}, "olares-traffic-policy-controller: not found"},
		{"wrong controller mode", []client.Object{direct, controller}, "retirement is not enabled"},
		{"unready controller", []client.Object{direct, unready}, "olares-traffic-policy-controller:"},
		{"missing shared auth", []client.Object{retired}, "authelia-backend: not found"},
		{"legacy two tenants", []client.Object{auth, alice, bob}, ""},
		{"legacy controller", []client.Object{auth, controller, alice, bob}, ""},
		{"retired controller without listener", []client.Object{auth, retired, alice, bob}, "retired without direct Auth listener"},
		{"legacy missing second proxy", []client.Object{auth, alice}, "user-system-bob/system-server: not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects := append([]client.Object{
				&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-alice"}},
				&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-bob"}},
			}, tc.workloads...)
			reader := fake.NewClientBuilder().WithObjects(objects...).Build()
			err := NewChecker(NewClientSource(reader)).Check(context.Background(), gates)
			var pending *NotReadyError
			if tc.failure == "" && err != nil || tc.failure != "" && (!errors.As(err, &pending) || !strings.Contains(err.Error(), tc.failure)) {
				t.Fatalf("got %v, want %q", err, tc.failure)
			}
		})
	}
}
