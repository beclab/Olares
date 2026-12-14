package platform

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/json"
)

var ServiceResource = schema.GroupVersionResource{Group: Resource.Group, Version: Resource.Version, Resource: "servicetrafficpolicies"}
var ChangeResource = schema.GroupVersionResource{Group: Resource.Group, Version: Resource.Version, Resource: "platformtrafficchanges"}

type document = map[string]any

// Assign the whole listener to one receiver. Shared identity and transport
// inventories stay in the platform baseline, never in a tenant's document.
func receiver(key string) string {
	switch {
	case key == "desktop-settings", strings.Contains(key, "infisical"):
		return "secrets"
	case strings.Contains(key, "files"):
		return "files"
	case strings.Contains(key, "integration"):
		return "integration"
	case strings.Contains(key, "market"), strings.Contains(key, "appstore"):
		return "market"
	case strings.Contains(key, "auth"):
		return "auth"
	case strings.Contains(key, "monitoring"), strings.Contains(key, "prometheus"):
		return "monitoring"
	case strings.Contains(key, "vault"):
		return "vault"
	case strings.Contains(key, "wizard"):
		return "wizard"
	case strings.Contains(key, "tapr"):
		return "tapr"
	case strings.Contains(key, "headscale"):
		return "headscale"
	case strings.Contains(key, "hami"):
		return "hami"
	case strings.Contains(key, "app-service"), strings.Contains(key, "settings"), strings.HasPrefix(key, "tenant-"):
		return "app-service"
	default:
		return "platform"
	}
}

func grouped(k string) bool {
	switch k {
	case "listeners", "ingressManifests", "meshManifests", "frameworkHTTP", "transportServices", "receiverHTTP":
		return true
	}
	return false
}

func splitDefaults() (map[string]document, error) {
	seed, err := Seed()
	if err != nil {
		return nil, err
	}
	spec := seed.Object["spec"].(document)
	raw, err := json.Marshal(rules.ReleaseReceivers())
	if err != nil {
		return nil, err
	}
	var http document
	if err = json.Unmarshal(raw, &http); err != nil {
		return nil, err
	}
	spec["receiverHTTP"] = http
	out := map[string]document{}
	part := func(id string) document {
		if out[id] == nil {
			out[id] = document{"service": id, "rules": document{}}
		}
		return out[id]["rules"].(document)
	}
	for k, v := range spec {
		if grouped(k) {
			rows, ok := v.(document)
			if !ok || len(rows) == 0 {
				return nil, fmt.Errorf("empty group %s", k)
			}
			for key, row := range rows {
				p := part(receiver(key))
				if p[k] == nil {
					p[k] = document{}
				}
				p[k].(document)[key] = row
			}
			continue
		}
		id := "platform"
		switch k {
		case "activation":
			id = "vault"
		case "authCallers", "tenantAuth":
			id = "auth"
		case "legacyMarketPrefix", "marketOperations":
			id = "market"
		case "legacyTAPR":
			id = "tapr"
		case "files":
			id = "files"
		case "wizardBootstrap":
			id = "wizard"
		}
		part(id)[k] = v
	}
	return out, nil
}

// The signed release defines the maximum privileges. Never compile arbitrary
// user-supplied native objects, identity selectors or header transformations.
var reviewed = sync.OnceValues(splitDefaults)

func serviceNames() ([]string, error) {
	parts, err := reviewed()
	return slices.Sorted(maps.Keys(parts)), err
}

func collect(service string, spec, merged document) error {
	limits, err := reviewed()
	if err != nil {
		return err
	}
	baseline, ok := limits[service]
	if !ok || len(spec) != 2 || spec["service"] != service {
		return fmt.Errorf("unexpected receiver %q", service)
	}
	fields, _ := spec["rules"].(document)
	allowed := baseline["rules"].(document)
	if len(fields) != len(allowed) {
		return fmt.Errorf("incomplete rules for %s", service)
	}
	for k, v := range fields {
		limit, ok := allowed[k]
		if !ok {
			return fmt.Errorf("unauthorized rule family %s", k)
		}
		if !grouped(k) {
			if !reflect.DeepEqual(v, limit) {
				return fmt.Errorf("unapproved change to %s/%s", service, k)
			}
			merged[k] = v
			continue
		}
		rows, _ := v.(document)
		approved := limit.(document)
		if len(rows) != len(approved) {
			return fmt.Errorf("incomplete %s/%s", service, k)
		}
		if merged[k] == nil {
			merged[k] = document{}
		}
		dest := merged[k].(document)
		for name, row := range rows {
			max, found := approved[name]
			if !found || dest[name] != nil {
				return fmt.Errorf("invalid owner of %s/%s", k, name)
			}
			switch k {
			case "receiverHTTP", "frameworkHTTP":
				// Only an ordered subset of this receiver's reviewed operations.
				ops, valid := row.([]any)
				if !valid || ops == nil {
					return fmt.Errorf("invalid operations")
				}
				rest := max.([]any)
				for _, op := range ops {
					idx := slices.IndexFunc(rest, func(v any) bool { return reflect.DeepEqual(v, op) })
					if idx < 0 {
						return fmt.Errorf("operation outside %s/%s", service, name)
					}
					rest = rest[idx+1:]
				}
			default:
				if !reflect.DeepEqual(max, row) {
					return fmt.Errorf("unapproved profile %s/%s", service, name)
				}
			}
			dest[name] = row
		}
	}
	return nil
}

func compileServices(names []string, get func(string) (string, bool)) (*rules.Revision, error) {
	merged := document{}
	for _, id := range names {
		raw, ok := get(id)
		if !ok {
			return nil, fmt.Errorf("missing receiver %s", id)
		}
		var spec document
		if err := json.Unmarshal([]byte(raw), &spec); err != nil {
			return nil, err
		}
		if err := collect(id, spec, merged); err != nil {
			return nil, err
		}
	}
	if merged["receiverHTTP"] == nil {
		return nil, fmt.Errorf("missing receiver inventory")
	}
	rev, _, err := Compile(&unstructured.Unstructured{Object: document{"spec": merged}})
	return rev, err
}

func policy(kind, name string, spec document) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: document{"apiVersion": Resource.GroupVersion().String(), "kind": kind, "metadata": document{"name": name}, "spec": spec}}
}

// Delivery contains canonical release documents, with no cluster identifiers.
func Delivery() (map[string]string, error) {
	parts, err := reviewed()
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(parts))
	result := map[string]string{}
	refs := []any{}
	total := 0
	add := func(id string, o *unstructured.Unstructured) error {
		b, err := o.MarshalJSON()
		if err != nil {
			return err
		}
		total += len(b)
		if len(b) > bundle.MaxSpecBytes || total > bundle.MaxBundleBytes {
			return fmt.Errorf("delivery exceeds budget at %s (%d bytes, total %d)", id, len(b), total)
		}
		result[id] = string(b)
		return nil
	}
	for _, id := range names {
		spec := runtime.DeepCopyJSON(parts[id])
		digest, err := bundle.ServiceDigest(spec)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", id, err)
		}
		name := id + "-v1"
		refs = append(refs, document{"service": id, "name": name, "digest": digest})
		if err = add(id, policy("ServiceTrafficPolicy", name, spec)); err != nil {
			return nil, err
		}
	}
	if len(refs) == 0 || len(refs) > bundle.MaxServices {
		return nil, fmt.Errorf("invalid release service count")
	}
	if err = add("root", policy("PlatformTrafficPolicy", Name, document{"defaultDeny": true, "services": refs})); err != nil {
		return nil, err
	}
	return result, nil
}
