package frameworkmesh

import (
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const MonitoringDesktopServer = "monitoring-desktop"
const MonitoringDesktopPrefix = "monitoring-desktop-"

func DesktopMonitoringGrants(tenant string) []unstructured.Unstructured {
	if !validTenant(tenant) || !rules.HasReceiver(MonitoringDesktopServer) {
		return nil
	}
	var matches []any
	for _, operation := range rules.FrameworkHTTP("monitoring-desktop-read") {
		path := strings.ReplaceAll(operation.Path, "{tenant}", tenant)
		match := httpMatch(operation.Method, path, operation.PathType, "")
		match["headers"] = []any{map[string]any{"name": "l5d-client-id", "type": "Exact", "value": desktopPeerIdentity(tenant)}}
		matches = append(matches, match)
	}
	if len(matches) == 0 {
		return nil
	}
	objects := routeObjects(MonitoringDesktopServer, MonitoringDesktopPrefix+tenant, matches, []any{principal("desktop", tenant)})
	rule := objects[0].Object["spec"].(map[string]any)["rules"].([]any)[0].(map[string]any)
	rule["filters"] = []any{setTenantHeader(tenant)}
	return append(objects, listener(MonitoringDesktopServer))
}

func DesktopMonitoringReceiver(tenant string, read func(kind, name string) (*unstructured.Unstructured, error)) bool {
	objects := DesktopMonitoringGrants(tenant)
	return len(objects) != 0 && checkReceiver(MonitoringDesktopServer, objects, read) == nil
}
