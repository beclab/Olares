package projection

import (
	"fmt"
	"maps"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

const policyGroup = "policy.linkerd.io"

type object = map[string]any

type Listener struct {
	Namespace string
	Workload  types.UID
	Port      int32
	Selector  map[string]string
}

// JWKS is served over end-to-end TLS by the same StatefulSet as the HTTP
// API. Reserve its listener separately, even without any desktop grants.
func (l Listener) jwks() bool {
	return l.Namespace == "os-framework" && l.Port == access.AppServiceJWKSPort && len(l.Selector) == 1 && l.Selector["tier"] == "app-service"
}

// Older installers also supplied the key listener. Servers deduplicates
// identical entries and rejects conflicting selectors in either format.
func (i *Installation) reserveJWKS() {
	for _, l := range i.Listeners {
		if l.Port != 6755 {
			continue
		}
		l.Port = access.AppServiceJWKSPort
		if l.jwks() && !slices.ContainsFunc(i.Listeners, func(x Listener) bool {
			return x.Workload == l.Workload && x.jwks()
		}) {
			i.Listeners = append(i.Listeners, l)
		}
	}
}

func (l Listener) name() string {
	return objectName("server", []any{l.Namespace, l.Workload, l.Port})
}

func resource(version, kind, namespace, name string, spec object) unstructured.Unstructured {
	return unstructured.Unstructured{Object: object{"apiVersion": version, "kind": kind, "metadata": object{"namespace": namespace, "name": name}, "spec": spec}}
}

// Servers includes protected listeners with no active grants. Removing
// the last authorization must not restore a permissive proxy default.
func Servers(listeners []Listener) ([]unstructured.Unstructured, error) {
	unique := map[string]Listener{}
	for _, l := range listeners {
		if len(validation.IsDNS1123Label(l.Namespace)) != 0 || l.Workload == "" || len(l.Selector) == 0 || l.Port < 1 || l.Port > 65535 {
			return nil, fmt.Errorf("invalid listener")
		}
		for k, v := range l.Selector {
			if len(validation.IsQualifiedName(k)) != 0 || v == "" || len(validation.IsValidLabelValue(v)) != 0 {
				return nil, fmt.Errorf("invalid listener selector")
			}
		}
		for _, other := range unique {
			if other.Namespace != l.Namespace || other.Port != l.Port {
				continue
			}
			if l.Workload == other.Workload {
				if !maps.Equal(l.Selector, other.Selector) {
					return nil, fmt.Errorf("inconsistent workload selector")
				}
			} else if overlaps(l.Selector, other.Selector) {
				return nil, fmt.Errorf("overlapping listeners")
			}
		}
		unique[l.name()] = l
	}
	var result []unstructured.Unstructured
	for _, key := range slices.Sorted(maps.Keys(unique)) {
		l := unique[key]
		labels := object{}
		for k, v := range l.Selector {
			labels[k] = v
		}
		policy := "deny"
		if l.jwks() {
			policy = "all-authenticated"
		}
		result = append(result, resource(policyGroup+"/v1beta3", "Server", l.Namespace, key, object{
			"port": int64(l.Port), "accessPolicy": policy, "proxyProtocol": "unknown", "podSelector": object{"matchLabels": labels},
		}))
	}
	return result, nil
}

// Two conjunctions of equality matches are disjoint only if they
// constrain at least one common key to different values.
func overlaps(a, b map[string]string) bool {
	for k, v := range a {
		if other, ok := b[k]; ok && other != v {
			return false
		}
	}
	return true
}
