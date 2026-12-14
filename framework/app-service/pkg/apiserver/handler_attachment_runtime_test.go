package apiserver

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestAttachmentRuntimeSelectsOnlyTheOwnedDesktop(t *testing.T) {
	app := &appapi.Application{Spec: appapi.ApplicationSpec{Owner: "alice", Name: "olares-app", Namespace: "user-space-alice", IsSysApp: true}}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-alice", Labels: map[string]string{security.NamespaceOwnerLabel: "alice", security.NamespaceTypeLabel: security.UserSpace}}}
	allowed, selector := workloadScope(app, ns, "alice")
	require.True(t, allowed)
	allowed, _ = workloadScope(app, ns, "bob")
	require.False(t, allowed)
	other := ns.DeepCopy()
	other.Labels[security.NamespaceOwnerLabel] = "bob"
	allowed, _ = workloadScope(app, other, "alice")
	require.False(t, allowed)

	deployment := func(name, namespace, label string) *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{"app": label}},
			Spec:       appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "settings", Env: []corev1.EnvVar{{Name: "PRIVATE", Value: "hidden-value"}}}}}}},
		}
	}
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		deployment("olares-app", ns.Name, "olares-app"), deployment("wizard", ns.Name, "wizard"), deployment("other-account", "user-space-bob", "olares-app"),
	).Build()
	result, err := readAttachmentWorkloads(t.Context(), reader, ns.Name, selector)
	require.NoError(t, err)
	require.Len(t, result.Deployments, 1)
	require.Equal(t, "settings", result.Deployments[0].Spec.Template.Spec.Containers[0].Name)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "hidden-value")
}
