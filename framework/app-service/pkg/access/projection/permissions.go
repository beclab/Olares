package projection

import (
	"fmt"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Permissions binds the executor only in explicitly handed-over namespaces.
type Permissions struct {
	Roles      []rbac.Role
	Bindings   []rbac.RoleBinding
	Namespaces rbac.ClusterRole
	Reader     rbac.ClusterRoleBinding
}

func rule(group string, resources, verbs []string, names ...string) rbac.PolicyRule {
	return rbac.PolicyRule{APIGroups: []string{group}, Resources: resources, Verbs: verbs, ResourceNames: names}
}

func (i Installation) Permissions() (Permissions, error) {
	var p Permissions
	actor := access.Executor
	subject := []rbac.Subject{{Kind: "ServiceAccount", Name: actor, Namespace: access.Namespace}}
	meta := metav1.ObjectMeta{Name: actor + "-runtime"}
	read := []string{"get", "list", "watch"}
	project := []string{"list", "watch", "create", "update", "delete"}
	add := func(namespace string, rules ...rbac.PolicyRule) {
		m := meta
		m.Namespace = namespace
		p.Roles = append(p.Roles, rbac.Role{ObjectMeta: m, Rules: rules})
		p.Bindings = append(p.Bindings, rbac.RoleBinding{ObjectMeta: m, Subjects: subject, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: meta.Name}})
	}
	// These runtime permissions are installed only after access-guard
	// is registered and verified. Only Helm creates system declarations.
	add(access.Namespace,
		rule(access.Group, []string{"appcapabilitysets", "appaccesspolicies", "appaccessrequests"}, read),
		rule("", []string{"serviceaccounts"}, []string{"get"}, access.Registrar, access.Executor))
	var spaces []string
	for _, h := range i.Network {
		if !h.Exclusive || h.UID == "" || len(validation.IsDNS1123Label(h.Name)) != 0 || h.Name == access.Namespace || slices.Contains(spaces, h.Name) {
			return Permissions{}, fmt.Errorf("invalid executor namespace")
		}
		spaces = append(spaces, h.Name)
		mesh := []string{"list", "watch"}
		managedMesh := false
		for _, m := range i.Mesh {
			if m.Name == h.Name && m.UID == h.UID && m.Exclusive && m.Release == h.Release {
				mesh = project
				managedMesh = true
			}
		}
		workloads := []string{"deployments", "replicasets", "statefulsets"}
		if i.DaemonNamespaces[h.Name] && managedMesh && (h.Name == "os-framework" || h.Name == "os-protected") {
			workloads = append(workloads, "daemonsets")
		}
		resources := []string{"servers", "meshtlsauthentications", "authorizationpolicies"}
		if managedMesh && access.ApplicationNamespace(h.Name) {
			resources = append(resources, "networkauthentications")
		}
		add(h.Name,
			rule("", []string{"pods", "services", "serviceaccounts"}, read),
			rule("apps", workloads, read),
			rule("discovery.k8s.io", []string{"endpointslices"}, []string{"list", "watch"}),
			rule("networking.k8s.io", []string{"networkpolicies"}, read),
			rule(policyGroup, resources, mesh),
			rule(gatewayGroup, []string{"httproutes"}, mesh),
			rule(policyGroup, []string{"serverauthorizations"}, []string{"list", "watch"}),
			rule(gatewayGroup, []string{"grpcroutes"}, []string{"list", "watch"}))
	}
	if len(spaces) == 0 {
		return Permissions{}, fmt.Errorf("missing executor namespace")
	}
	spaces = append(spaces, access.Namespace)
	slices.Sort(spaces)
	p.Namespaces = rbac.ClusterRole{ObjectMeta: meta, Rules: []rbac.PolicyRule{rule("", []string{"namespaces"}, []string{"get"}, spaces...), rule("admissionregistration.k8s.io", []string{"validatingwebhookconfigurations"}, []string{"get"}, access.GuardName), rule("app.bytetrade.io", []string{"applications"}, read)}}
	p.Reader = rbac.ClusterRoleBinding{ObjectMeta: meta, Subjects: subject, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: meta.Name}}
	return p, nil
}
