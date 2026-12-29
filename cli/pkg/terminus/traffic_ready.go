package terminus

import (
	"context"
	"fmt"
	"time"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func helmOwned(obj meta.Object, name, namespace string) bool {
	a := obj.GetAnnotations()
	return a["meta.helm.sh/release-name"] == name && a["meta.helm.sh/release-namespace"] == namespace && obj.GetLabels()[managedBy] == "Helm"
}

func (r *Rollout) validReceipt(receipt *core.ConfigMap, owner, space types.UID) bool {
	a := receipt.Annotations
	return owner != "" && space != "" && r.uid != "" && receipt.UID != "" && receipt.DeletionTimestamp == nil && a[installation] == string(r.uid) && a[namespaceUID] == string(space) && a[ownerUID] == string(owner)
}

// WaitForAccess is a cutover barrier. Only TPC resolves workloads or writes
// policies. Read each kind once per poll, including the current generation.
func (r *Rollout) WaitForAccess(ctx context.Context, c client.Reader, user string, uid types.UID) error {
	ns := "user-space-" + user
	if user == "" || uid == "" || r.uid == "" || len(r.RequiredPolicies) == 0 || len(r.projection) != 64 {
		return fmt.Errorf("incomplete access release")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var pending string
	err := wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
		var control core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: Namespace}, &control); err != nil {
			return false, err
		}
		if control.UID != r.uid || control.DeletionTimestamp != nil {
			return false, fmt.Errorf("access installation changed")
		}
		var space core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: ns}, &space); err != nil {
			return false, err
		}
		account := new(unstructured.Unstructured)
		account.SetGroupVersionKind(users.GroupVersion().WithKind("User"))
		if err := c.Get(ctx, client.ObjectKey{Name: user}, account); err != nil {
			return false, err
		}
		expected := r.sources[ns]
		if expected == "" {
			expected = r.workloads[ns]
		}
		if expected == "" || space.UID != expected || space.DeletionTimestamp != nil || space.Annotations[installation] != string(r.uid) || account.GetUID() != uid || account.GetDeletionTimestamp() != nil {
			return false, fmt.Errorf("tenant changed")
		}
		if space.Status.Phase != core.NamespaceActive || space.Labels["bytetrade.io/ns-owner"] != user ||
			space.Labels["bytetrade.io/ns-type"] != "user-space" || space.Labels["gateway.olares.io/entry-enabled"] != "true" {
			return false, fmt.Errorf("inactive tenant entry")
		}
		var receipt core.ConfigMap
		if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "entry-" + ns}, &receipt); err != nil {
			return false, err
		}
		if !r.validReceipt(&receipt, uid, expected) {
			return false, fmt.Errorf("tenant registration changed")
		}
		live := map[string]*unstructured.Unstructured{}
		for _, kind := range []string{"AppAccessPolicy", "AppCapabilitySet"} {
			list := new(unstructured.UnstructuredList)
			list.SetAPIVersion("access.olares.io/v1alpha1")
			list.SetKind(kind + "List")
			if err := c.List(ctx, list, client.InNamespace(Namespace), client.MatchingLabels{"app.kubernetes.io/managed-by": "Helm"}); err != nil {
				return false, err
			}
			if list.GetContinue() != "" || list.GetRemainingItemCount() != nil && *list.GetRemainingItemCount() != 0 {
				return false, fmt.Errorf("partial access release")
			}
			for i := range list.Items {
				o := &list.Items[i]
				pin, pinned := o.GetAnnotations()[installation]
				if helmOwned(o, "os-framework", "os-framework") && (!pinned || pin == string(r.uid)) && o.GetDeletionTimestamp() == nil && o.GetUID() != "" && o.GetGeneration() > 0 {
					live[kind+"/"+o.GetName()] = o
				}
			}
		}
		for name, scope := range r.RequiredPolicies {
			if scope == "wizard" && account.GetAnnotations()["bytetrade.io/wizard-status"] == "completed" {
				continue
			}
			if scope == "tenant" || scope == "wizard" {
				scope = ns
			}
			pending = name
			p := live["AppAccessPolicy/"+name]
			if p == nil {
				return false, nil
			}
			target, _, _ := unstructured.NestedString(p.Object, "spec", "system", "targetRef")
			if !currentGrant(p, live["AppCapabilitySet/"+target], scope, r.projection) {
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("waiting for current access policy %s: %w", pending, err)
	}
	return nil
}

func currentGrant(p, set *unstructured.Unstructured, scope, projection string) bool {
	if p == nil || set == nil || p.GetUID() == "" || set.GetUID() == "" || projection == "" {
		return false
	}
	status := func(o *unstructured.Unstructured, path ...string) string {
		v, _, _ := unstructured.NestedString(o.Object, append([]string{"status"}, path...)...)
		return v
	}
	gen, _, _ := unstructured.NestedInt64(p.Object, "status", "observedGeneration")
	targetGen, _, _ := unstructured.NestedInt64(p.Object, "status", "observedTargetGeneration")
	state, _, _ := unstructured.NestedString(p.Object, "spec", "desiredState")
	identities, _, _ := unstructured.NestedStringMap(p.Object, "status", "identities")
	count, _, _ := unstructured.NestedInt64(p.Object, "status", "matchedInstances")
	if count != int64(len(identities)) || identities[scope] == "" {
		return false
	}
	if source, _, _ := unstructured.NestedString(p.Object, "spec", "system", "source", "namespaceType"); source == "Platform" && (count != 1 || status(p, "publication", "sourceDigest") != identities[scope]) {
		return false
	}
	return state == "Active" && gen > 0 && gen == p.GetGeneration() && targetGen > 0 && targetGen == set.GetGeneration() &&
		status(p, "phase") == "Applied" && status(p, "observedProjection") == projection &&
		status(p, "publication", "uid") == string(p.GetUID()) && status(p, "publication", "targetUID") == string(set.GetUID()) && status(set, "publication", "uid") == string(set.GetUID())
}
