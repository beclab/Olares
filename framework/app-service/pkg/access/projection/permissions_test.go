package projection

import (
	"slices"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
)

func TestExecutorScope(t *testing.T) {
	i, _ := installed(t)
	p, err := i.Permissions()
	require.NoError(t, err)
	require.Len(t, p.Roles, 4)
	require.Len(t, p.Namespaces.Rules, 3)
	require.Equal(t, []string{"os-app-access", "os-framework", "user-space-alice", "user-space-bob"}, p.Namespaces.Rules[0].ResourceNames)
	require.Equal(t, []string{"get"}, p.Namespaces.Rules[0].Verbs)
	creates := 0
	for j, role := range p.Roles {
		b := p.Bindings[j]
		require.Equal(t, role.Namespace, b.Namespace)
		require.Equal(t, role.Name, b.RoleRef.Name)
		require.Len(t, b.Subjects, 1)
		require.Equal(t, access.Executor, b.Subjects[0].Name)
		require.Equal(t, access.Namespace, b.Subjects[0].Namespace)
		for _, r := range role.Rules {
			require.NotContains(t, r.Verbs, "*")
			require.NotContains(t, r.Resources, "*")
			require.NotContains(t, r.Resources, "secrets")
			require.NotContains(t, r.Resources, "serviceaccounts/token")
			if slices.Contains(r.Verbs, "delete") {
				require.NotEqual(t, access.Namespace, role.Namespace)
				if role.Namespace != "os-framework" {
					require.Equal(t, []string{"networkpolicies"}, r.Resources)
				}
			}
			require.NotContains(t, r.Resources, "leases")
			require.NotContains(t, r.Resources, "events")
			if role.Namespace == access.Namespace {
				if slices.Contains(r.Verbs, "create") {
					require.Equal(t, []string{access.Group}, r.APIGroups)
					require.Equal(t, []string{"appcapabilitysets"}, r.Resources)
					require.Equal(t, []string{"create"}, r.Verbs)
					creates++
					continue
				}
				if slices.Contains(r.Resources, "serviceaccounts") {
					require.Equal(t, []string{access.Registrar, access.Executor}, r.ResourceNames)
				} else {
					require.ElementsMatch(t, []string{"appaccessrequests", "appaccesspolicies", "appcapabilitysets"}, r.Resources)
					require.ElementsMatch(t, []string{"get", "list", "watch"}, r.Verbs)
				}
				for _, verb := range r.Verbs {
					require.Contains(t, []string{"get", "list", "watch"}, verb)
				}
			}
		}
	}
	require.Equal(t, 1, creates)
	i.Network[0].Exclusive = false
	_, err = i.Permissions()
	require.Error(t, err)
	_, err = Installation{}.Permissions()
	require.Error(t, err)
}
