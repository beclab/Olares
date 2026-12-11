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
	typ := "PathPrefix"
	var paths []string
	switch entry {
	case "private":
		paths = []string{"/api", "/provider", "/share_link", "/upload", "/seafhttp", "/seahub"}
	case "desktop":
		paths = []string{"/seahub"}
	case "settings":
		paths = []string{"/api/resources", "/api/nodes"}
	case "share":
		paths = []string{"/api", "/upload", "/videos"}
	case "client":
		typ = "Exact"
		paths = []string{"/seahub/api/v2.1/search-file/", "/system/configuration/encoding", "/api/share/smb_share_user/", "/api/search/get_directory/", "/api/search/sync_search/", "/provider/get_search_folder_status", "/provider/update_search_folder_paths", "/provider/get_dataset_folder_status", "/provider/update_dataset_folder_paths"}
	default:
		return nil
	}
	var matches []any
	for _, path := range paths {
		methods := []string{""}
		if entry == "client" {
			switch path {
			case "/system/configuration/encoding":
				methods = []string{"GET", "POST"}
			case "/api/share/smb_share_user/":
				methods = []string{"GET", "POST", "DELETE"}
			case "/api/search/sync_search/", "/provider/get_search_folder_status", "/provider/update_search_folder_paths", "/provider/get_dataset_folder_status", "/provider/update_dataset_folder_paths":
				methods = []string{"POST"}
			default:
				methods = []string{"GET"}
			}
		}
		for _, method := range methods {
			m := httpMatch(method, path, typ, "")
			m["headers"] = []any{
				map[string]any{"name": "l5d-client-id", "type": "Exact", "value": desktopPeerIdentity(tenant)},
				map[string]any{"name": "X-Olares-Files-Entry", "type": "Exact", "value": entry},
			}
			matches = append(matches, m)
		}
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
