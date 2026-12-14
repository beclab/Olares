package platform

import (
	"crypto/sha256"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"k8s.io/apimachinery/pkg/util/validation"
)

// A new receiver opts in with an isolated workload label, a dedicated
// ServiceAccount and a deny-by-default Linkerd listener. Publishers cannot
// supply selectors, peer identities, header filters or Kubernetes objects.
func businessID(id string) bool {
	return strings.HasPrefix(id, "svc-") && len(id) <= 40 && len(validation.IsDNS1123Label(id)) == 0
}

func businessNamespace(ns string) bool { return ns == "os-framework" || ns == "os-platform" }

// The decision digest covers the entire selection. Optional receivers may
// change only with that decision. The mandatory release set cannot shrink.
func selectedNames(selection document) ([]string, error) {
	names, err := serviceNames()
	if err != nil {
		return nil, err
	}
	rows, _ := selection["services"].([]any)
	if len(rows) > bundle.MaxServices {
		return nil, fmt.Errorf("too many selected services")
	}
	for _, raw := range rows {
		ref, _ := raw.(document)
		if id := str(ref, "service"); businessID(id) {
			names = append(names, id)
		}
	}
	return names, nil
}

var exactPath = regexp.MustCompile("^(/[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*)+/?$")

func safePath(p string) bool { return len(p) <= 512 && exactPath.MatchString(p) }

func addBusiness(service string, spec, merged document) error {
	fields, _ := spec["rules"].(document)
	http, _ := fields["http"].(document)
	port, _ := http["port"].(int64)
	ns := str(http, "namespace")
	grants, _ := http["grants"].([]any)
	if len(spec) != 2 || spec["service"] != service || len(fields) != 1 || len(http) != 3 || !businessNamespace(ns) ||
		port < 1024 || port > 65535 || slices.Contains([]int64{4140, 4143, 4190, 4191, 28080}, port) ||
		grants == nil || len(grants) > 128 {
		return fmt.Errorf("invalid HTTP receiver %s", service)
	}
	listeners, _ := merged["listeners"].(document)
	callers, _ := merged["callers"].(document)
	calls, _ := merged["protectedHTTP"].([]any)
	if listeners == nil || callers == nil || calls == nil || listeners[service] != nil || len(calls)+len(grants) > 512 {
		return fmt.Errorf("invalid or over-budget listener inventory")
	}
	listeners[service] = document{"port": port, "enrollment": ns, "selector": document{
		"app": service, "traffic.olares.io/protected-http": "required", "linkerd.io/control-plane-ns": "os-mesh",
	}}
	for _, raw := range grants {
		grant, _ := raw.(document)
		name, source, sourceNS := str(grant, "name"), str(grant, "source"), str(grant, "namespace")
		method, path := str(grant, "method"), str(grant, "path")
		if len(grant) != 5 || len(validation.IsDNS1123Label(name)) != 0 || !businessID(source) || !businessNamespace(sourceNS) ||
			!slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, method) || !safePath(path) {
			return fmt.Errorf("invalid exact HTTP permission on %s", service)
		}
		// Keep the namespace in the reference even when two workloads use the
		// same SA name. Changing either dependency replaces the old binding.
		key := sourceNS + "-" + source
		callers[key] = document{"namespace": sourceNS, "serviceAccount": source, "selector": document{"app": source}}
		id := fmt.Sprintf("svc-http-%x", sha256.Sum256([]byte(service+"/"+name)))[:41]
		calls = append(calls, document{"id": id, "listenerRef": service, "callerRef": key, "method": method, "path": document{"type": "Exact", "value": path}})
	}
	merged["protectedHTTP"] = calls
	return nil
}

// Existing groups already define the authenticated principal, tenant binding
// and handler. A publisher may extend read operations only within that API.
// Templates, administrative actions and regular expressions stay pinned.
func additionalRead(group string, op document) bool {
	if len(op) != 4 || str(op, "method") != "GET" || str(op, "pathType") != "Exact" || !strings.HasPrefix(str(op, "name"), "ext-") || len(str(op, "name")) > 40 {
		return false
	}
	p := str(op, "path")
	if !safePath(p) {
		return false
	}
	var prefix string
	switch group {
	case "market-desktop-read":
		prefix = "/app-store/api/v2/market/"
	case "monitoring-desktop-read":
		prefix = "/kapis/monitoring.kubesphere.io/v1alpha3/cluster/"
	case "tenant-settings":
		prefix = "/app-service/v1/hardware/"
	default:
		return false
	}
	rest, ok := strings.CutPrefix(p, prefix)
	return ok && len(rest) > 0 && !strings.Contains(rest, "/")
}

func validateOperations(service, family, group string, row, limit any) error {
	ops, ok := row.([]any)
	if !ok || ops == nil || len(ops) > 64 {
		return fmt.Errorf("invalid operations for %s/%s", service, group)
	}
	reviewed := limit.([]any)
	seen := map[string]bool{}
	for _, raw := range ops {
		op, _ := raw.(document)
		key := str(op, "method") + " " + str(op, "path")
		if seen[key] {
			return fmt.Errorf("duplicate operation in %s/%s", service, group)
		}
		seen[key] = true
		if slices.ContainsFunc(reviewed, func(v any) bool { return reflect.DeepEqual(v, raw) }) {
			continue
		}
		if family == "frameworkHTTP" && additionalRead(group, op) {
			// A selected subset cannot rename a built-in operation or impersonate
			// a reserved endpoint by dropping it before adding its replacement.
			if !slices.ContainsFunc(reviewed, func(v any) bool { return str(v.(document), "path") == str(op, "path") }) {
				continue
			}
		}
		if family == "receiverHTTP" && len(op) == 3 && rules.AdditionalFileRead(group, rules.Operation{Method: str(op, "method"), Path: str(op, "path"), PathType: str(op, "pathType")}) {
			continue
		}
		return fmt.Errorf("operation outside %s/%s", service, group)
	}
	return nil
}
