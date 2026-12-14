package rules

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Operation is a bounded HTTP permission on a reviewed listener. Peer,
// tenant, host and workspace constraints are supplied by the receiver profile.
type Operation struct {
	Method   string `json:"method"`
	Path     string `json:"path"`
	PathType string `json:"pathType"`
}

type ReceiverHTTP map[string][]Operation

var literalPath = regexp.MustCompile("^(/[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*)+/?$")

// Validate only the language of a release. The controller checks the ownership
// and permission ceiling against the installation-bound first CR selection.
func (groups ReceiverHTTP) Validate() error {
	if len(groups) == 0 {
		return fmt.Errorf("missing receiver inventory")
	}
	for name, rows := range groups {
		if name == "" || rows == nil || len(rows) > 64 {
			return fmt.Errorf("invalid receiver group %q", name)
		}
		for i, v := range rows {
			path := v.Path
			// Provider roles authorize POST and exact operation names only.
			// A tenant endpoint must contain exactly one substituted segment.
			switch {
			case strings.HasPrefix(name, "integration-"):
				if len(rows) > 1 || v.PathType != "Exact" || v.Method != "POST" || strings.Count(path, "/{tenant}/") != 1 {
					return fmt.Errorf("invalid tenant operation for %s", name)
				}
				path = strings.Replace(path, "/{tenant}/", "/tenant/", 1)
			case name == "desktop-settings" || strings.HasPrefix(name, "infisical-"):
				if v.Method != "POST" || v.PathType != "Exact" {
					return fmt.Errorf("invalid secret operation for %s", name)
				}
			}
			if len(v.Path) > 512 || !literalPath.MatchString(path) || slices.Contains(rows[:i], v) ||
				!(v.PathType == "PathPrefix" && v.Method == "" || v.PathType == "Exact" && slices.Contains(httpMethods, v.Method)) {
				return fmt.Errorf("invalid or duplicate operation in %s", name)
			}
		}
	}
	return nil
}

func Operations(group string) []Operation {
	return slices.Clone(current().ReceiverHTTP[group])
}
