package frameworkmesh

import (
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"strings"
)

// Each route has a distinct owner in its URL. Integration independently checks
// the token, the workload peer, and RBAC for that exact tenant and operation.
func IntegrationTenantGrant(tenant, operation string) []unstructured.Unstructured {
	if !validTenant(tenant) {
		return nil
	}
	namespace, account := "user-space-"+tenant, "bytetrade-controller"
	switch operation {
	case "space-account":
	case "backup-password":
		namespace, account = "os-framework", "backup-cluster-view"
	default:
		return nil
	}
	ops := rules.Operations("integration-" + operation)
	if len(ops) != 1 {
		return nil
	}
	op := ops[0]
	objects := routeObjects("integration-api", "integration-"+operation+"-"+tenant, []any{httpMatch(op.Method, strings.Replace(op.Path, "{tenant}", tenant, 1), op.PathType, "")}, []any{serviceAccount(namespace, account)})
	for i := range objects {
		objects[i].SetNamespace("os-protected")
	}
	return objects
}

func IntegrationSpaceReceiver(tenant string, read func(kind, name string) (*unstructured.Unstructured, error)) bool {
	objects := IntegrationTenantGrant(tenant, "space-account")
	if len(objects) == 0 {
		return false
	}
	s := server("integration-api", 8090, map[string]any{"app": "integration"})
	s.SetNamespace("os-protected")
	return checkReceiver("integration-api", append(objects, s), read) == nil
}
