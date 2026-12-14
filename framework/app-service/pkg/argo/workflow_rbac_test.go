package argo

import (
	"testing"

	"github.com/stretchr/testify/require"
	rbac "k8s.io/api/rbac/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestWorkflowRoleOnlyPatchesCorePods(t *testing.T) {
	c := fake.NewSimpleClientset()
	for _, ns := range []string{"workflows-alice", "workflows-bob"} {
		for attempt := 0; attempt < 2; attempt++ {
			require.NoError(t, createWorkflowRole(c, ns))
			require.NoError(t, createWorkflowRoleBinding(c, ns))
		}
		role, err := c.RbacV1().Roles(ns).Get(t.Context(), workflowRoleName, meta.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, []rbac.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"patch"}}}, role.Rules)
		binding, err := c.RbacV1().RoleBindings(ns).Get(t.Context(), workflowRoleBindingName, meta.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, rbac.RoleRef{Kind: "Role", Name: role.Name, APIGroup: rbac.GroupName}, binding.RoleRef)
		require.Equal(t, []rbac.Subject{{Kind: "ServiceAccount", Namespace: ns, Name: "default"}}, binding.Subjects)
	}
}
