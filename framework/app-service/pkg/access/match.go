package access

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"strings"
)

var (
	literalPath  = regexp.MustCompile(`^(/[a-zA-Z0-9_-]+)+$`)
	invalidMatch = errors.New("invalid HTTP match")
)

type HTTPMatch struct {
	Method, Path string
	PathType     string `json:",omitempty"`
}

func parseMatch(def map[string]any) (HTTPMatch, error) {
	var m HTTPMatch
	// Do not silently drop unsupported constraints from a raw catalog.
	for key := range def {
		switch key {
		case "name", "method", "pathType", "path", "allowedSources":
		default:
			return m, invalidMatch
		}
	}
	m.Method, _ = def["method"].(string)
	m.Path, _ = def["path"].(string)
	if v, ok := def["pathType"]; ok {
		kind, _ := v.(string)
		if kind == "" {
			return m, invalidMatch
		}
		if kind != "Exact" {
			m.PathType = kind
		}
	}
	_, _, err := m.GatewayPath()
	return m, err
}

// GatewayPath validates without translating the user's expression. Never
// let an omitted type take Gateway API's more permissive PathPrefix default.
func (m HTTPMatch) GatewayPath() (string, string, error) {
	switch m.Method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE":
	default:
		return "", "", invalidMatch
	}
	if len(m.Path) > 512 {
		return "", "", invalidMatch
	}
	kind := m.PathType
	if kind == "" {
		kind = "Exact"
	}
	switch kind {
	case "Exact", "PathPrefix":
		if literalPath.MatchString(m.Path) {
			return kind, m.Path, nil
		}
	case "RegularExpression":
		if validExpression(m.Path) {
			return kind, m.Path, nil
		}
	}
	return "", "", invalidMatch
}

func validExpression(path string) bool {
	if !strings.HasPrefix(path, "^/") || !strings.HasSuffix(path, "$") || strings.ContainsAny(path, "%# \t\r\n") || strings.Contains(path, "(?") {
		return false
	}
	// A top-level alternative can escape textual anchors. Require both anchors
	// around the entire expression, not just its first and last branches.
	tree, err := syntax.Parse(path, syntax.Perl)
	if err != nil || tree.Op != syntax.OpConcat || tree.Sub[0].Op != syntax.OpBeginText || tree.Sub[len(tree.Sub)-1].Op != syntax.OpEndText {
		return false
	}
	re, err := regexp.Compile(path)
	return err == nil && !re.MatchString("/")
}
