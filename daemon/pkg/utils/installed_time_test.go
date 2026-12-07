package utils

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes/fake"
)

func TestInstalledTimeForOwner(t *testing.T) {
	owner := &unstructured.Unstructured{}
	owner.SetName("alice")
	owner.SetCreationTimestamp(metav1.NewTime(time.Unix(100, 0)))
	auth := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "authelia-backend", Namespace: "os-framework"}}
	auth.Spec.Template.Spec.Containers = []corev1.Container{{Name: "authelia", Env: []corev1.EnvVar{{Name: "OLARES_ENTRY_VERIFY", Value: "true"}}}}
	fresh := fake.NewSimpleClientset(auth)
	got, err := installedTimeForOwner(context.Background(), fresh, owner)
	if err != nil || got == nil || *got != 100 || len(fresh.Actions()) != 1 {
		t.Fatalf("fresh time %v, error %v, actions %v", got, err, fresh.Actions())
	}
	legacy := fake.NewSimpleClientset(&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "system-server", Namespace: "user-system-alice", CreationTimestamp: metav1.NewTime(time.Unix(200, 0))}})
	got, err = installedTimeForOwner(context.Background(), legacy, owner)
	if err != nil || got == nil || *got != 200 {
		t.Fatalf("legacy time %v, error %v", got, err)
	}
	if _, err := installedTimeForOwner(context.Background(), fake.NewSimpleClientset(), owner); !apierrors.IsNotFound(err) {
		t.Fatalf("missing legacy deployment: %v", err)
	}
}
