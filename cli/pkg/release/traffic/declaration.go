package traffic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/validation"
)

// The packager accepts only the platform-approved dynamic selector. Workload
// declarations cannot opt a cluster or tenant namespace into controller RBAC.
type platform struct {
	Opaque    map[string][]int `yaml:"opaquePorts"`
	Daemons   []string         `yaml:"daemonNamespaces"`
	Protected []object         `yaml:"protectedSources"`
	Gateway   object           `yaml:"gateway"`
}

type declarations struct {
	platform
	accounts  map[string]string
	workloads map[string]string
	sources   map[string]string
	routes    map[string][]route
	listeners map[string]string
}

func loadDeclarations(src string) (*declarations, error) {
	raw, err := os.ReadFile(filepath.Join(src, "platform.yaml"))
	if err != nil {
		return nil, err
	}
	d := &declarations{accounts: map[string]string{}, workloads: map[string]string{}, sources: map[string]string{}, routes: map[string][]route{}, listeners: map[string]string{}}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err = dec.Decode(&d.platform); err != nil {
		return nil, err
	}
	return d, nil
}

func field(o object, k string) string { v, _ := o[k].(string); return v }
func child(o object, k string) object { v, _ := o[k].(object); return v }
func dns(s string) bool               { return len(validation.IsDNS1123Subdomain(s)) == 0 }
func port(v any) bool                 { n, ok := v.(int); return ok && n > 0 && n <= 65535 }

func (d *declarations) bind(o object, source bool) (string, error) {
	ns, sa, app := field(o, "namespace"), field(o, "serviceAccount"), field(o, "application")
	ref := child(o, "workloadRef")
	kind, name := field(ref, "kind"), field(ref, "name")
	if !dns(sa) || sa == "default" || len(ref) != 3 || ref["apiVersion"] != "apps/v1" || (kind != "DaemonSet" && kind != "Deployment" && kind != "StatefulSet") {
		return "", fmt.Errorf("invalid service account or workloadRef")
	}
	if ns == "os-gateway" {
		sel := child(ref, "selector")
		match := child(sel, "matchLabels")
		if !source || d.Gateway["namespace"] != ns || d.Gateway["application"] != app || d.Gateway["serviceAccount"] != sa || kind != "Deployment" || len(sel) != 1 || len(match) == 0 || !maps.EqualFunc(match, child(d.Gateway, "matchLabels"), func(a, b any) bool { v, ok := a.(string); return ok && v == b }) {
			return "", fmt.Errorf("unapproved gateway selector")
		}
		name = "@" + app
	} else {
		if !dns(name) || (ns != "os-framework" && ns != "os-protected") {
			return "", fmt.Errorf("invalid workload identity")
		}
		if source && ns == "os-protected" && !slices.ContainsFunc(d.Protected, func(p object) bool {
			return p["namespace"] == ns && p["application"] == app && p["serviceAccount"] == sa && p["workload"] == name && kind == "Deployment"
		}) {
			return "", fmt.Errorf("unapproved protected source")
		}
	}
	if kind == "DaemonSet" && !slices.Contains(d.Daemons, ns) {
		return "", fmt.Errorf("unapproved DaemonSet scope")
	}
	workload, account := ns+"/"+kind+"/"+name, ns+"/"+sa
	if old := d.accounts[account]; old != "" && old != workload {
		return "", fmt.Errorf("shared account %s", account)
	}
	if old := d.workloads[workload]; old != "" && old != account {
		return "", fmt.Errorf("conflicting workload %s", workload)
	}
	d.accounts[account], d.workloads[workload] = workload, account
	if source {
		id := ns + "/" + app
		if prev := d.sources[id]; prev != "" && prev != workload {
			return "", fmt.Errorf("conflicting source %s", id)
		}
		d.sources[id] = workload
	}
	return workload, nil
}

func (d *declarations) target(t object) (string, error) {
	name := field(t, "targetPort")
	if len(t) != 7 || len(validation.IsDNS1035Label(field(t, "service"))) != 0 || len(validation.IsDNS1123Label(field(t, "portName"))) != 0 || !port(t["port"]) || !port(t["targetPort"]) && len(validation.IsValidPortName(name)) != 0 {
		return "", fmt.Errorf("invalid target or port")
	}
	w, err := d.bind(t, false)
	if err != nil {
		return "", err
	}
	if n, ok := t["targetPort"].(int); ok && slices.Contains(d.Opaque[field(t, "namespace")+"/"+field(t, "serviceAccount")], n) {
		return "", fmt.Errorf("HTTP target overlaps an opaque port")
	}
	key := field(t, "namespace") + "/" + field(t, "service") + "/" + field(t, "portName")
	binding := fmt.Sprintf("%s/%v/%v", w, t["port"], t["targetPort"])
	if old := d.listeners[key]; old != "" && old != binding {
		return "", fmt.Errorf("conflicting Service port %s", key)
	}
	d.listeners[key] = binding
	return fmt.Sprintf("%s/%v", w, t["targetPort"]), nil
}

func (d *declarations) source(s object) error {
	if !dns(field(s, "application")) || !dns(field(s, "serviceAccount")) || s["serviceAccount"] == "default" {
		return fmt.Errorf("invalid source identity")
	}
	if s["namespaceType"] == "UserSpace" && len(s) == 3 {
		return nil
	}
	if s["namespaceType"] != "Platform" || len(s) != 5 {
		return fmt.Errorf("invalid platform source or missing workloadRef")
	}
	_, err := d.bind(s, true)
	return err
}

func eligible(cap, src object) bool {
	raw, ok := cap["allowedSources"]
	if !ok {
		return true
	}
	rules, _ := raw.([]any)
	for _, v := range rules {
		r, _ := v.(object)
		if src["namespaceType"] == "UserSpace" && r["type"] == "AnySystemApp" && len(r) == 1 {
			return true
		}
		if r["application"] != src["application"] || r["serviceAccount"] != src["serviceAccount"] {
			continue
		}
		if src["namespaceType"] == "UserSpace" && r["type"] == "SystemApp" && len(r) == 3 || src["namespaceType"] == "Platform" && r["type"] == "Platform" && r["namespace"] == src["namespace"] && len(r) == 4 {
			return true
		}
	}
	return false
}

type route struct {
	kind, path, sources string
	expression          *regexp.Regexp
}

func (r route) overlaps(other route) bool {
	if r.path == other.path {
		return true
	}
	if r.expression != nil && other.kind == "Exact" {
		return r.expression.MatchString(other.path)
	}
	if other.expression != nil && r.kind == "Exact" {
		return other.expression.MatchString(r.path)
	}
	return r.kind == "PathPrefix" && strings.HasPrefix(other.path, r.path+"/") || other.kind == "PathPrefix" && strings.HasPrefix(r.path, other.path+"/")
}

var exactPath = regexp.MustCompile("^(/[a-zA-Z0-9_-]+)+$")

func (d *declarations) capability(listener string, cap object) error {
	path, kind, method := field(cap, "path"), field(cap, "pathType"), field(cap, "method")
	if !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"}, method) || len(path) > 512 {
		return fmt.Errorf("invalid HTTP method or path")
	}
	r := route{kind: kind, path: path}
	switch kind {
	case "RegularExpression":
		re, err := regexp.Compile(path)
		tree, parseErr := syntax.Parse(path, syntax.Perl)
		if err != nil || parseErr != nil || tree.Op != syntax.OpConcat || tree.Sub[0].Op != syntax.OpBeginText || tree.Sub[len(tree.Sub)-1].Op != syntax.OpEndText ||
			!strings.HasPrefix(path, "^/") || !strings.HasSuffix(path, "$") || re.MatchString("/") || strings.Contains(path, "(?") || strings.ContainsAny(path, "%# \r\t\n") {
			return fmt.Errorf("invalid route expression")
		}
		r.expression = re
	case "Exact", "PathPrefix":
		if !exactPath.MatchString(path) {
			return fmt.Errorf("invalid literal route")
		}
	default:
		return fmt.Errorf("invalid path type")
	}
	for k := range cap {
		switch k {
		case "name", "method", "path", "pathType", "allowedSources":
		default:
			return fmt.Errorf("unknown capability field %s", k)
		}
	}
	if v, ok := cap["allowedSources"]; ok {
		sources, _ := v.([]any)
		if len(sources) == 0 {
			return fmt.Errorf("empty allowedSources")
		}
		rules := []string{}
		var wildcard, instance bool
		for _, v := range sources {
			src, ok := v.(object)
			if !ok {
				return fmt.Errorf("invalid source eligibility")
			}
			if src["type"] != "AnySystemApp" && src["type"] != "AnyUserApp" && (!dns(field(src, "serviceAccount")) || field(src, "serviceAccount") == "default" || !dns(field(src, "application"))) {
				return fmt.Errorf("invalid eligible identity")
			}
			switch src["type"] {
			case "SystemApp":
				if len(src) != 3 {
					return fmt.Errorf("invalid system eligibility")
				}
			case "AppInstance", "Platform":
				instance = instance || src["type"] == "AppInstance"
				if len(src) != 4 || len(validation.IsDNS1123Label(field(src, "namespace"))) != 0 {
					return fmt.Errorf("invalid scoped eligibility")
				}
			case "AnySystemApp", "AnyUserApp":
				wildcard = wildcard || src["type"] == "AnyUserApp"
				if len(src) != 1 {
					return fmt.Errorf("invalid wildcard eligibility")
				}
			default:
				return fmt.Errorf("unknown source type")
			}
			raw, err := json.Marshal(src)
			if err != nil {
				return err
			}
			rules = append(rules, string(raw))
		}
		slices.Sort(rules)
		if wildcard && instance || len(slices.Compact(rules)) != len(rules) {
			return fmt.Errorf("duplicate or conflicting eligible sources")
		}
		r.sources = strings.Join(rules, "\n")
	}
	key := listener + " " + method
	for _, prev := range d.routes[key] {
		if prev.sources != r.sources && r.overlaps(prev) {
			return fmt.Errorf("conflicting source restrictions for %s %s", key, path)
		}
	}
	d.routes[key] = append(d.routes[key], r)
	return nil
}
