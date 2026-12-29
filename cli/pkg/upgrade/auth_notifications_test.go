package upgrade

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestAuthNotifications(t *testing.T) {
	ctx := context.Background()
	packaged, err := notificationTarget("../../../framework/notifications/.olares/config/cluster/deploy")
	require.NoError(t, err)
	require.Contains(t, packaged.Image, "notifications-api:")
	one := int32(1)
	deployment := func(name, container, key string) *appsv1.Deployment {
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: common.NamespaceOsFramework, Generation: 1}}
		d.Spec.Replicas = &one
		d.Spec.Template.Spec.Containers = []corev1.Container{{Name: container, Image: "old", Env: []corev1.EnvVar{{Name: key, Value: "os.users"}}}}
		d.Status = appsv1.DeploymentStatus{ObservedGeneration: 1, Replicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, UpdatedReplicas: 1}
		return d
	}
	middleware := func(name string) *unstructured.Unstructured {
		m := &unstructured.Unstructured{}
		m.SetAPIVersion("apr.bytetrade.io/v1alpha1")
		m.SetKind("MiddlewareRequest")
		m.SetNamespace(common.NamespaceOsFramework)
		m.SetName(name)
		require.NoError(t, unstructured.SetNestedSlice(m.Object, []any{map[string]any{"name": "users"}}, "spec", "nats", "subjects"))
		return m
	}
	receiver := deployment("notifications-server", "notifications-api", "NATS_SUBJECT_SYSTEM_USERS")
	publisher := deployment("authelia-backend", "authelia", authSubjectEnv)
	k := fake.NewClientBuilder().WithObjects(receiver.DeepCopy(), publisher.DeepCopy(), middleware("notifications-nats"), middleware("authelia-nats")).Build()
	get := func() (*appsv1.Deployment, *corev1.Container) {
		d, c, err := notificationDeployment(ctx, k, receiver.Name, "notifications-api")
		require.NoError(t, err)
		return d, c
	}
	require.Error(t, cutoverNotifications(ctx, k, packaged, true))
	require.NoError(t, cutoverNotifications(ctx, k, packaged, false))
	staged, c := get()
	require.Equal(t, packaged.Image, c.Image)
	require.Equal(t, "true", notificationEnv(*c, legacyAuthEnv))
	require.Equal(t, "os.auth.*", notificationEnv(*c, receiverSubjectEnv))
	require.Equal(t, "os.users", notificationEnv(*c, "NATS_SUBJECT_SYSTEM_USERS"))
	require.NoError(t, cutoverNotifications(ctx, k, packaged, false))
	again, _ := get()
	require.Equal(t, staged.ResourceVersion, again.ResourceVersion)
	require.Error(t, ensureNotificationPermission(ctx, k, "notifications-nats", "auth.*", "allow", "deny"))

	// Simulate Helm's three-way merge. Only the live object carries the
	// transition variable, so it survives even when other env vars change.
	manifest := func(d *appsv1.Deployment) []byte {
		raw, err := json.Marshal(d)
		require.NoError(t, err)
		return raw
	}
	desired := receiver.DeepCopy()
	target := &desired.Spec.Template.Spec.Containers[0]
	target.Image = packaged.Image
	setNotificationEnv(target, receiverSubjectEnv, "os.auth.*")
	setNotificationEnv(target, "OTHER", "changed")
	meta, err := strategicpatch.NewPatchMetaFromStruct(appsv1.Deployment{})
	require.NoError(t, err)
	patch, err := strategicpatch.CreateThreeWayMergePatch(manifest(receiver), manifest(desired), manifest(staged), meta, true)
	require.NoError(t, err)
	merged, err := strategicpatch.StrategicMergePatch(manifest(staged), patch, appsv1.Deployment{})
	require.NoError(t, err)
	var actual appsv1.Deployment
	require.NoError(t, json.Unmarshal(merged, &actual))
	require.Equal(t, "true", notificationEnv(actual.Spec.Template.Spec.Containers[0], legacyAuthEnv))
	require.NoError(t, k.Update(ctx, &actual))
	auth, a, err := notificationDeployment(ctx, k, publisher.Name, "authelia")
	require.NoError(t, err)
	setNotificationEnv(a, authSubjectEnv, "")
	a.ReadinessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/readyz"}}}
	require.NoError(t, k.Update(ctx, auth))
	auth.Status.ReadyReplicas = 0
	require.NoError(t, k.Status().Update(ctx, auth))
	require.ErrorContains(t, cutoverNotifications(ctx, k, packaged, true), "not ready")
	_, c = get()
	require.Equal(t, "true", notificationEnv(*c, legacyAuthEnv))
	auth.Status.ReadyReplicas = 1
	require.NoError(t, k.Status().Update(ctx, auth))
	require.NoError(t, cutoverNotifications(ctx, k, packaged, true))
	done, c := get()
	require.Empty(t, notificationEnv(*c, legacyAuthEnv))
	require.Equal(t, "changed", notificationEnv(*c, "OTHER"))
	require.NoError(t, cutoverNotifications(ctx, k, packaged, false))
	require.NoError(t, cutoverNotifications(ctx, k, packaged, true))
	again, _ = get()
	require.Equal(t, done.ResourceVersion, again.ResourceVersion)
}

func TestAuthNotificationReadiness(t *testing.T) {
	pods := []corev1.Pod{{Status: corev1.PodStatus{PodIP: "192.0.2.5"}}}
	const data = `{"connections":[{"ip":"192.0.2.5","subscriptions_list":["os.users","os.auth.*"]}]}`
	for _, tc := range []struct {
		json  string
		ready bool
	}{
		{data, true}, {strings.Replace(data, "192.0.2.5", "192.0.2.6", 1), false},
		{strings.Replace(data, "os.auth.*", "os.groups", 1), false},
		{strings.Replace(data, "os.users", "os.groups", 1), false},
	} {
		ok, err := authSubscribed([]byte(tc.json), pods)
		require.NoError(t, err)
		require.Equal(t, tc.ready, ok)
	}
}
