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
	return a["meta.helm.sh/release-name"] == name && a["meta.helm.sh/release-namespace"] == namespace && obj.GetLabels()["app.kubernetes.io/managed-by"] == "Helm"
}

// WaitForAccess is a cutover barrier. Only TPC resolves workloads or writes
// policies. Read each kind once per poll, including the current generation.
func (r *Rollout) WaitForAccess(ctx context.Context, c client.Reader, user string, uid types.UID) error {
	ns := "user-space-" + user
	if uid == "" || r.uid == "" || len(r.required) == 0 || r.projection == "" {
		return fmt.Errorf("incomplete access release")
	}
	var pending string
	err := wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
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
		live := map[string]*unstructured.Unstructured{}
		for _, kind := range []string{"AppCapabilitySet", "AppAccessPolicy"} {
			list := new(unstructured.UnstructuredList)
			list.SetAPIVersion("access.olares.io/v1alpha1")
			list.SetKind(kind + "List")
			if err := c.List(ctx, list, client.InNamespace(Namespace), client.MatchingLabels{"app.kubernetes.io/managed-by": "Helm"}); err != nil {
				return false, err
			}
			if list.GetContinue() != "" {
				return false, fmt.Errorf("partial access release")
			}
			for i := range list.Items {
				o := &list.Items[i]
				if helmOwned(o, Chart, Namespace) && o.GetAnnotations()[installation] == string(r.uid) && o.GetDeletionTimestamp() == nil && o.GetUID() != "" && o.GetGeneration() > 0 {
					live[kind+"/"+o.GetName()] = o
				}
			}
		}
		for name, scope := range r.required {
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
	return state == "Active" && gen > 0 && gen == p.GetGeneration() && targetGen > 0 && targetGen == set.GetGeneration() &&
		status(p, "phase") == "Applied" && status(p, "observedProjection") == projection && status(p, "identities", scope) != "" &&
		status(p, "publication", "uid") == string(p.GetUID()) && status(p, "publication", "targetUID") == string(set.GetUID()) && status(set, "publication", "uid") == string(set.GetUID())
}
