package frameworkmesh

import (
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const FilesDesktopServer = "files-desktop-http"
const FilesDesktopPrefix = "desktop-files-"

// Files retains object- and share-level authorization. Each entrance is
// constrained to the URL surface exposed by that site's frontend.
func DesktopFilesGrant(tenant, entry string) []unstructured.Unstructured {
	if !validTenant(tenant) || !rules.HasReceiver(FilesDesktopServer) {
		return nil
	}
	var matches []any
	for _, op := range rules.Operations("files-" + entry) {
		m := httpMatch(op.Method, op.Path, op.PathType, "")
		m["headers"] = []any{
			map[string]any{"name": "l5d-client-id", "type": "Exact", "value": desktopPeerIdentity(tenant)},
			map[string]any{"name": "X-Olares-Files-Entry", "type": "Exact", "value": entry},
		}
		matches = append(matches, m)
	}
	if len(matches) == 0 {
		return nil
	}
	objects := routeObjects(FilesDesktopServer, FilesDesktopPrefix+entry+"-"+tenant, matches, []any{serviceAccount("user-space-"+tenant, desktopAccount)})
	rule := objects[0].Object["spec"].(map[string]any)["rules"].([]any)[0].(map[string]any)
	rule["filters"] = []any{setTenantHeader(tenant)}
	return objects
}

func DesktopFilesReceiver(tenant, entry string, read func(kind, name string) (*unstructured.Unstructured, error)) bool {
	objects := DesktopFilesGrant(tenant, entry)
	return len(objects) != 0 && checkReceiver(FilesDesktopServer, append(objects, listener(FilesDesktopServer)), read) == nil
}
