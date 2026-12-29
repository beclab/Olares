package routecontrol

import (
	"context"
	"fmt"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"reflect"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func entryAccepted(o *unstructured.Unstructured, section string) bool {
	if o.GetGeneration() <= 0 || o.GetDeletionTimestamp() != nil {
		return false
	}
	policy := o.GetKind() != "HTTPRoute"
	field, ref := "parents", "parentRef"
	if policy {
		field, ref = "ancestors", "ancestorRef"
	}
	parents, _, _ := unstructured.NestedSlice(o.Object, "status", field)
	for _, raw := range parents {
		item, _ := raw.(map[string]any)
		parent, _, _ := unstructured.NestedMap(item, ref)
		ns := parent["namespace"]
		if ns == nil {
			ns = o.GetNamespace()
		}
		if item["controllerName"] != "gateway.envoyproxy.io/gatewayclass-controller" || ns != defaultGatewayNS || parent["name"] != defaultGatewayName ||
			(parent["kind"] != nil && parent["kind"] != "Gateway") || (parent["group"] != nil && parent["group"] != gatewayGVK.Group) ||
			(parent["sectionName"] != section && (!policy || parent["sectionName"] != nil)) {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(item, "conditions")
		if entryConditions(conditions, o.GetGeneration(), "Accepted") && (policy || entryConditions(conditions, o.GetGeneration(), "ResolvedRefs")) {
			return true
		}
	}
	return false
}

func entryConditions(conditions []any, generation int64, key string) bool {
	for _, item := range conditions {
		c, _ := item.(map[string]any)
		if c["type"] == key {
			return generation > 0 && c["observedGeneration"] == generation && c["status"] == "True"
		}
	}
	return false
}

// Never adopt a namesake, even if it has all expected labels. Every change
// invalidates status until the gateway observes the new generation.
func syncEntry(ctx context.Context, c client.Client, desired *unstructured.Unstructured, section string, remove bool) (bool, error) {
	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(desired.GroupVersionKind())
	err := c.Get(ctx, client.ObjectKeyFromObject(desired), current)
	if apierrors.IsNotFound(err) {
		if remove {
			return true, nil
		}
		return false, c.Create(ctx, desired.DeepCopy())
	}
	if err != nil {
		return false, err
	}
	owner, want := metav1.GetControllerOf(current), metav1.GetControllerOf(desired)
	if owner == nil || want == nil || owner.UID == "" || owner.UID != want.UID || current.GetLabels()[entryLabel] != string(want.UID) ||
		owner.Name != want.Name || owner.Kind != want.Kind || owner.APIVersion != want.APIVersion {
		return false, fmt.Errorf("foreign Entry object")
	}
	if current.GetDeletionTimestamp() != nil {
		return false, nil
	}
	if remove {
		if desired.GetUID() != "" && desired.GetUID() != current.GetUID() {
			return false, fmt.Errorf("replaced Entry object")
		}
		uid, rv := current.GetUID(), current.GetResourceVersion()
		if uid == "" || rv == "" {
			return false, fmt.Errorf("unversioned Entry object")
		}
		return false, client.IgnoreNotFound(c.Delete(ctx, current, client.Preconditions{UID: &uid, ResourceVersion: &rv}))
	}
	if !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]) {
		current.Object["spec"] = desired.Object["spec"]
		return false, c.Update(ctx, current)
	}
	return entryAccepted(current, section), nil
}

// The receiver grants access. The route writer only verifies that grant and
// cannot silently adopt a replacement or a broader namespace authorization.
func verifyEntryGrant(ctx context.Context, c client.Reader, namespace string, uid types.UID) error {
	grant := new(unstructured.Unstructured)
	grant.SetGroupVersionKind(referenceGrantGVK)
	key := client.ObjectKey{Namespace: authNamespace, Name: "entry-auth-" + namespace}
	if err := c.Get(ctx, key, grant); err != nil {
		return err
	}
	want := entryGrantSpec(namespace)
	if uid == "" || grant.GetUID() != uid || grant.GetDeletionTimestamp() != nil || !reflect.DeepEqual(grant.Object["spec"], want) {
		return fmt.Errorf("unbound Entry verification grant")
	}
	return nil
}

func entryGrantSpec(namespace string) map[string]any {
	return map[string]any{
		"from": []any{
			map[string]any{"group": gatewayGVK.Group, "kind": "HTTPRoute", "namespace": namespace},
			map[string]any{"group": securityPolicyGVK.Group, "kind": "SecurityPolicy", "namespace": namespace},
		},
		"to": []any{map[string]any{"group": "", "kind": "Service", "name": authBackend}},
	}
}
