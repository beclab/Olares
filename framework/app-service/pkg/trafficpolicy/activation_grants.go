package trafficpolicy

import (
	"context"
	"fmt"
	"reflect"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// VerifyActivationGrants performs no writes. Rebuild the three SystemDefault
// bindings from live identities, without treating projection status as proof
// of workload ownership or looking up ordinary application grants.
func VerifyActivationGrants(ctx context.Context, reader client.Reader, space string) error {
	r := &releaseMeshReconciler{system: systemCatalog(), reader: reader, direct: true}
	want := capabilityRecord(r.system)
	caps := &unstructured.Unstructured{}
	caps.SetGroupVersionKind(want.GroupVersionKind())
	if err := reader.Get(ctx, client.ObjectKeyFromObject(want), caps); err != nil {
		return err
	}
	if caps.GetUID() == "" || caps.GetDeletionTimestamp() != nil || !reflect.DeepEqual(caps.Object["spec"], want.Object["spec"]) {
		return fmt.Errorf("activation capability is not current")
	}
	count := 0
	for _, route := range r.system.Routes {
		if route.Receiver != "vault" {
			continue
		}
		target, err := r.systemTarget(ctx, "os-framework", route, caps)
		if err != nil {
			return err
		}
		for _, id := range route.Sources {
			endpoint := r.system.Sources[id]
			source, _, err := r.nativeEndpoint(ctx, space, endpoint)
			if err != nil {
				return err
			}
			expected := r.expectedGrant(space, route, endpoint, source, target)
			live := &unstructured.Unstructured{}
			live.SetGroupVersionKind(expected.GroupVersionKind())
			if err = reader.Get(ctx, client.ObjectKeyFromObject(expected), live); err != nil {
				return err
			}
			if !currentSystemGrant(live, expected) {
				return fmt.Errorf("activation grant %s is not current", expected.GetName())
			}
			count++
		}
	}
	if count != 3 {
		return fmt.Errorf("incomplete tenant activation grants")
	}
	return nil
}

func currentSystemGrant(live, want *unstructured.Unstructured) bool {
	if live.GetUID() == "" || live.GetGeneration() < 1 || live.GetDeletionTimestamp() != nil ||
		live.GetName() != want.GetName() || live.GetNamespace() != want.GetNamespace() || live.GetLabels()[systemTargetLabel] != want.GetLabels()[systemTargetLabel] ||
		!reflect.DeepEqual(live.Object["spec"], want.Object["spec"]) {
		return false
	}
	conditions, _, _ := unstructured.NestedSlice(live.Object, "status", "conditions")
	if len(conditions) != 1 {
		return false
	}
	c, _ := conditions[0].(map[string]any)
	return c["type"] == "Projected" && c["status"] == "True" && c["reason"] == "Applied" && c["observedGeneration"] == live.GetGeneration()
}
