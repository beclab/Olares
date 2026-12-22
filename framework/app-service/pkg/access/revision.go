package access

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// ListenerName and RouteName must also reproduce pre-upgrade deletion keys.
func ListenerName(namespace string, workload types.UID, port int32) string {
	return "server-" + hashJSON([]any{namespace, workload, port})[:24]
}

func RouteName(listener string, match HTTPMatch) string {
	if match.PathType == "Exact" {
		match.PathType = ""
	}
	return "route-" + hashJSON([]any{listener, match})[:24]
}

// Only the executor can append keys, and only for routes derivable from
// the published receiver and current definitions. These keys are never
// consulted when selecting a caller or authorizing a request.
func routeHistory(set *unstructured.Unstructured) (map[string]any, bool, error) {
	target, err := PublishedReceiver(set)
	if err != nil {
		return nil, false, err
	}
	defs, err := capabilityIndex(set)
	if err != nil {
		return nil, false, err
	}
	history, found, err := unstructured.NestedMap(set.Object, "status", "routeHistory")
	if err != nil {
		return nil, false, err
	}
	if !found {
		history = make(map[string]any, len(defs))
	}
	before := len(history)
	listener := ListenerName(target.Namespace, target.WorkloadUID, target.TargetPort)
	for _, d := range defs {
		history[RouteName(listener, d.match)] = true
	}
	if len(history) > 2048 {
		return nil, false, fmt.Errorf("route history capacity exceeded for %s", set.GetName())
	}
	return history, len(history) != before, nil
}

func RetainedRoutes(set *unstructured.Unstructured) ([]string, error) {
	history, _, err := routeHistory(set)
	return slices.Sorted(maps.Keys(history)), err
}

// A revision can only change capabilities. Binding changes require a
// distinct logical object. Never lose the last copy of a retired route.
func canRevise(old, next *unstructured.Unstructured) bool {
	if !Published(old) || !declared(old) || !declared(next) || !reflect.DeepEqual(old.Object["status"], next.Object["status"]) {
		return false
	}
	before, _, _ := unstructured.NestedMap(old.Object, "spec")
	after, _, _ := unstructured.NestedMap(next.Object, "spec")
	switch old.GetKind() {
	case setKind:
		delete(before, "capabilities")
		delete(after, "capabilities")
		if !reflect.DeepEqual(before, after) {
			return false
		}
		if _, pending, err := routeHistory(old); err != nil || pending {
			return false
		}
		_, _, err := routeHistory(next)
		return err == nil
	case policyKind:
		if before["desiredState"] != "Active" || stringAt(old, "spec", "system", "targetRef") == "" {
			return false
		}
		unstructured.RemoveNestedField(before, "system", "capabilities")
		unstructured.RemoveNestedField(after, "system", "capabilities")
		return reflect.DeepEqual(before, after)
	}
	return false
}
