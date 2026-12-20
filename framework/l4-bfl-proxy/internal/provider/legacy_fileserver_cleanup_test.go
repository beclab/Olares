package provider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func legacyRole(name, registryRef string) *rbacv1.ClusterRole {
	r := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if registryRef != "" {
		r.Annotations = map[string]string{
			"provider-registry-ref": registryRef,
			"provider-service-ref":  "10.0.0.9:80",
		}
	}
	return r
}

func legacyBinding(role string) *rbacv1.ClusterRoleBinding {
	return &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "user:" + role},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role},
		Subjects:   []rbacv1.Subject{{Kind: "User", Name: "alice"}},
	}
}

func TestCleanupLegacyFileserverObjects(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, rbacv1.AddToScheme(scheme))

	ns := "user-system-alice"
	marked := map[string]string{fileServerNodeServiceAnnotation: "true"}
	svc := func(ns, name string, ann map[string]string) *corev1.Service {
		return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Annotations: ann}}
	}

	keepRoles := []*rbacv1.ClusterRole{
		// Owned by the settings chart, Files' share entrance and Files itself.
		legacyRole("alice:files-frontend-domain-settings", "user-space-alice/settings-svc"),
		legacyRole("alice:files-frontend-domain-share", "user-space-alice/share-svc"),
		legacyRole("alice:files-frontend-domain", "user-space-alice/files-frontend-svc"),
		legacyRole("alice:files-frontend-svc", "user-space-alice/files-frontend-svc"),
		legacyRole("alice:files-provider-svc", "os-framework/files-provider-svc"),
		// Right name, but not pointing at this user's files-* Service.
		legacyRole("alice:files-frontend-domain-x", "user-system-bob/files-x"),
		legacyRole("alice:files-frontend-domain-y", ""),
	}
	dropRoles := []*rbacv1.ClusterRole{
		legacyRole("alice:files-frontend-domain-olares", ns+"/files-olares"),
		legacyRole("alice:files-frontend-domain-worker", ns+"/files-worker"),
		legacyRole("bob:files-frontend-domain-olares", "user-system-bob/files-olares"),
	}

	objs := []client.Object{
		svc(ns, "files-olares", marked),
		svc("user-system-bob", "files-worker", marked),
		svc(ns, "files-other", nil),                     // not marked
		svc(ns, "authelia-backend", marked),             // not files-*
		svc("user-space-alice", "files-olares", marked), // wrong namespace
		// A binding with the right name but bound elsewhere is not ours.
		&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "user:alice:files-frontend-domain-worker"},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "something-else"},
		},
	}
	for _, r := range keepRoles {
		objs = append(objs, r, legacyBinding(r.Name))
	}
	for _, r := range dropRoles {
		objs = append(objs, r)
		if r.Name != "alice:files-frontend-domain-worker" {
			objs = append(objs, legacyBinding(r.Name))
		}
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()

	ctx := context.Background()
	require.NoError(t, CleanupLegacyFileserverObjects(ctx, cl, cl))
	// Safe to run again.
	require.NoError(t, CleanupLegacyFileserverObjects(ctx, cl, cl))

	exists := func(obj client.Object, key types.NamespacedName) bool {
		err := cl.Get(ctx, key, obj)
		if apierrors.IsNotFound(err) {
			return false
		}
		require.NoError(t, err)
		return true
	}
	svcExists := func(ns, name string) bool {
		return exists(&corev1.Service{}, types.NamespacedName{Namespace: ns, Name: name})
	}
	roleExists := func(name string) bool {
		return exists(&rbacv1.ClusterRole{}, types.NamespacedName{Name: name})
	}
	bindingExists := func(name string) bool {
		return exists(&rbacv1.ClusterRoleBinding{}, types.NamespacedName{Name: name})
	}

	assert.False(t, svcExists(ns, "files-olares"))
	assert.False(t, svcExists("user-system-bob", "files-worker"))
	assert.True(t, svcExists(ns, "files-other"))
	assert.True(t, svcExists(ns, "authelia-backend"))
	assert.True(t, svcExists("user-space-alice", "files-olares"))

	for _, r := range keepRoles {
		assert.True(t, roleExists(r.Name), r.Name)
		assert.True(t, bindingExists("user:"+r.Name), r.Name)
	}
	for _, r := range dropRoles {
		assert.False(t, roleExists(r.Name), r.Name)
	}
	assert.False(t, bindingExists("user:alice:files-frontend-domain-olares"))
	assert.False(t, bindingExists("user:bob:files-frontend-domain-olares"))
	assert.True(t, bindingExists("user:alice:files-frontend-domain-worker"), "binding to another role is kept")
}
