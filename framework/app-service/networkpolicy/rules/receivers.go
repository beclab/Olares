package rules

import (
	"fmt"
	"regexp"
	"slices"
)

// Operation is a bounded HTTP permission on a reviewed listener. Peer,
// tenant, host and workspace constraints are supplied by the receiver profile.
type Operation struct {
	Method   string `json:"method"`
	Path     string `json:"path"`
	PathType string `json:"pathType"`
}

type ReceiverHTTP map[string][]Operation

func exact(method string, paths ...string) []Operation {
	var out []Operation
	for _, p := range paths {
		out = append(out, Operation{method, p, "Exact"})
	}
	return out
}

func prefixes(paths ...string) []Operation {
	var out []Operation
	for _, p := range paths {
		out = append(out, Operation{"", p, "PathPrefix"})
	}
	return out
}

// ReleaseReceivers describes the maximum reviewed operations for each
// existing privilege. A service version can independently withdraw operations
// without changing the grants of other entrants on the same port.
func ReleaseReceivers() ReceiverHTTP {
	return ReceiverHTTP{
		"desktop-settings":              exact("POST", "/ListSecret", "/RetrieveSecret", "/CreateSecret", "/UpdateSecret", "/DeleteSecret"),
		"infisical-user-events":         exact("POST", "/user/create", "/user/delete"),
		"infisical-integration-secrets": exact("POST", "/ListSecret", "/RetrieveSecret"),
		"infisical-provider-secrets":    exact("POST", "/ListSecret", "/RetrieveSecret", "/CreateSecret", "/DeleteSecret", "/UpdateSecret"),
		"files-private":                 prefixes("/api", "/provider", "/share_link", "/upload", "/seafhttp", "/seahub"),
		"files-desktop":                 prefixes("/seahub"),
		"files-settings":                prefixes("/api/resources", "/api/nodes"),
		"files-share":                   prefixes("/api", "/upload", "/videos"),
		"files-client": slices.Concat(
			exact("GET", "/seahub/api/v2.1/search-file/", "/system/configuration/encoding"),
			exact("POST", "/system/configuration/encoding"),
			exact("GET", "/api/share/smb_share_user/"), exact("POST", "/api/share/smb_share_user/"), exact("DELETE", "/api/share/smb_share_user/"),
			exact("GET", "/api/search/get_directory/"),
			exact("POST", "/api/search/sync_search/", "/provider/get_search_folder_status", "/provider/update_search_folder_paths", "/provider/get_dataset_folder_status", "/provider/update_dataset_folder_paths")),
		"integration-space-account":   exact("POST", "/native/tenant/{tenant}/space-account"),
		"integration-backup-password": exact("POST", "/native/tenant/{tenant}/backup-password"),
	}
}

// The installed Files provider role covers /seahub/api/* for the
// authenticated desktop client only. Never extend the public share profile.
var seahubRead = regexp.MustCompile("^/seahub/api/([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+/?$")

func AdditionalFileRead(group string, op Operation) bool {
	return group == "files-client" && op.Method == "GET" && op.PathType == "Exact" && len(op.Path) <= 512 && seahubRead.MatchString(op.Path)
}

func (groups ReceiverHTTP) Validate() error {
	limits := ReleaseReceivers()
	if len(groups) != len(limits) {
		return fmt.Errorf("incomplete receiver inventory")
	}
	for name, rows := range groups {
		reviewed, ok := limits[name]
		if !ok || rows == nil {
			return fmt.Errorf("invalid receiver group")
		}
		for i, v := range rows {
			if (!slices.Contains(reviewed, v) && !AdditionalFileRead(name, v)) || slices.Contains(rows[:i], v) {
				return fmt.Errorf("unreviewed or duplicate operation in %s", name)
			}
		}
	}
	return nil
}

func Operations(group string) []Operation {
	return slices.Clone(current().ReceiverHTTP[group])
}

func ReceiverPaths(group string) []string {
	var out []string
	for _, op := range current().ReceiverHTTP[group] {
		out = append(out, op.Path)
	}
	return out
}
