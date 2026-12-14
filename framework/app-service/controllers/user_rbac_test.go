package controllers

import (
	"testing"

	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestUserCleanupLeavesOtherBindings(t *testing.T) {
	ctx := t.Context()
	alice := meta.ObjectMeta{Name: "alice", UID: types.UID("a"), Labels: map[string]string{iam.UserReferenceLabel: "alice"}}
	local := alice
	local.Namespace = "user-space-alice"
	bob := meta.ObjectMeta{Name: "bob", UID: types.UID("b"), Labels: map[string]string{iam.UserReferenceLabel: "bob"}}
	c := fake.NewClientBuilder().WithObjects(&rbac.ClusterRoleBinding{ObjectMeta: alice}, &rbac.RoleBinding{ObjectMeta: local}, &rbac.ClusterRoleBinding{ObjectMeta: bob}).Build()
	controller := &UserController{Client: c}
	require.NoError(t, controller.deleteRoleBindings(ctx, &iam.User{ObjectMeta: alice}))
	require.True(t, apierrors.IsNotFound(c.Get(ctx, client.ObjectKey{Name: "alice"}, &rbac.ClusterRoleBinding{})))
	require.True(t, apierrors.IsNotFound(c.Get(ctx, client.ObjectKey{Name: "alice", Namespace: local.Namespace}, &rbac.RoleBinding{})))
	require.NoError(t, c.Get(ctx, client.ObjectKey{Name: "bob"}, &rbac.ClusterRoleBinding{}))
}
