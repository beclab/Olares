package terminus

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"helm.sh/helm/v3/pkg/releaseutil"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

func helmOwned(obj meta.Object, name, namespace string) bool {
	a := obj.GetAnnotations()
	return a["meta.helm.sh/release-name"] == name && a["meta.helm.sh/release-namespace"] == namespace && obj.GetLabels()[managedBy] == "Helm"
}

func (r *Rollout) validReceipt(receipt *core.ConfigMap, owner, space types.UID) bool {
	a := receipt.Annotations
	return owner != "" && space != "" && r.uid != "" && receipt.UID != "" && receipt.DeletionTimestamp == nil && a[installation] == string(r.uid) && a[namespaceUID] == string(space) && a[ownerUID] == string(owner)
}

const rolloutMode = "access.olares.io/rollout"

// Use the static objects shipped in the installer to detect missing or
// replaced declarations, including on resume. Never read Helm history.
func accessObjects(dir string) (map[string]*unstructured.Unstructured, error) {
	files, err := filepath.Glob(filepath.Join(dir, "wizard/config/os-framework/templates/deploy/access-cr-*.yaml"))
	if err != nil {
		return nil, err
	}
	objects := map[string]*unstructured.Unstructured{}
	required := false
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		docs := releaseutil.SplitManifests(string(data))
		if len(docs) == 0 {
			return nil, fmt.Errorf("empty access template %s", filepath.Base(file))
		}
		for _, doc := range docs {
			var o unstructured.Unstructured
			if yaml.Unmarshal([]byte(doc), &o) != nil {
				return nil, fmt.Errorf("invalid access template %s", filepath.Base(file))
			}
			key := o.GetKind() + "/" + o.GetName()
			if o.GetAPIVersion() != "access.olares.io/v1alpha1" || o.GetNamespace() != Namespace || o.GetName() == "" || objects[key] != nil ||
				o.GetKind() != "AppAccessPolicy" && o.GetKind() != "AppCapabilitySet" {
				return nil, fmt.Errorf("invalid access declaration %s", key)
			}
			if o.GetKind() == "AppAccessPolicy" {
				switch o.GetAnnotations()[rolloutMode] {
				case "":
					required = true
				case "activation", "optional":
				default:
					return nil, fmt.Errorf("invalid rollout for %s", key)
				}
			}
			objects[key] = &o
		}
	}
	if !required {
		return nil, fmt.Errorf("missing required access policies")
	}
	for key, o := range objects {
		if o.GetKind() != "AppAccessPolicy" {
			continue
		}
		target, _, _ := unstructured.NestedString(o.Object, "spec", "system", "targetRef")
		if objects["AppCapabilitySet/"+target] == nil {
			return nil, fmt.Errorf("missing target for %s", key)
		}
	}
	return objects, nil
}

// WaitForAccess is only a cutover barrier. TPC issues grants independently
// while applications are initializing and reports the result on each policy.
func (r *Rollout) WaitForAccess(ctx context.Context, c client.Reader, dir, user string, uid types.UID) error {
	ns := "user-space-" + user
	if user == "" || uid == "" || r.uid == "" || len(r.projection) != 64 {
		return fmt.Errorf("incomplete access release")
	}
	expected, err := accessObjects(dir)
	if err != nil {
		return err
	}
	var pending string
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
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
				key := kind + "/" + o.GetName()
				want := expected[key]
				if want == nil || !helmOwned(o, common.ChartNameOSFramework, common.NamespaceOsFramework) ||
					pinned && pin != string(r.uid) || o.GetDeletionTimestamp() != nil || o.GetUID() == "" || o.GetGeneration() < 1 {
					continue
				}
				if want.GetAnnotations()[rolloutMode] == o.GetAnnotations()[rolloutMode] && reflect.DeepEqual(want.Object["spec"], o.Object["spec"]) {
					live[key] = o
				}
			}
		}

		activation := ""
		for key, want := range expected {
			if want.GetKind() != "AppAccessPolicy" || want.GetAnnotations()[rolloutMode] == "optional" {
				continue
			}
			target, _, _ := unstructured.NestedString(want.Object, "spec", "system", "targetRef")
			if currentGrant(live[key], live["AppCapabilitySet/"+target], ns, r.projection) {
				continue
			}
			if want.GetAnnotations()[rolloutMode] == "activation" {
				activation = key
				continue
			}
			pending = key
			return false, nil
		}
		var controller apps.Deployment
		if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: Name}, &controller); err != nil {
			return false, err
		}
		revision, err := r.controllerRevision(&controller)
		if err != nil {
			pending = Name
			return false, nil
		}
		if revision != r.projection {
			return false, fmt.Errorf("traffic controller release changed")
		}
		pending = activation
		return r.tenantCurrent(ctx, c, user, uid, activation == "")
	})
	if err != nil {
		return fmt.Errorf("waiting for controller readiness %s: %w", pending, err)
	}
	return nil
}

func (r *Rollout) tenantCurrent(ctx context.Context, c client.Reader, user string, uid types.UID, activationReady bool) (bool, error) {
	ns := "user-space-" + user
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
	spaceUID := r.sources[ns]
	if spaceUID == "" {
		spaceUID = r.workloads[ns]
	}
	if spaceUID == "" || space.UID != spaceUID || space.DeletionTimestamp != nil || space.Annotations[installation] != string(r.uid) || account.GetUID() != uid || account.GetDeletionTimestamp() != nil {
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
	if !r.validReceipt(&receipt, uid, spaceUID) {
		return false, fmt.Errorf("tenant registration changed")
	}
	return activationReady || account.GetAnnotations()["bytetrade.io/wizard-status"] == "completed", nil
}

func currentGrant(p, set *unstructured.Unstructured, tenant, projection string) bool {
	if p == nil || set == nil || p.GetUID() == "" || set.GetUID() == "" || projection == "" {
		return false
	}
	state, _, _ := unstructured.NestedString(p.Object, "spec", "desiredState")
	if state != "Active" || p.GetGeneration() < 1 || set.GetGeneration() < 1 {
		return false
	}
	status, _ := p.Object["status"].(map[string]any)
	pub, _ := status["publication"].(map[string]any)
	if status["phase"] != "Applied" || status["observedProjection"] != projection || status["observedGeneration"] != p.GetGeneration() ||
		status["observedTargetGeneration"] != set.GetGeneration() || pub["uid"] != string(p.GetUID()) || pub["targetUID"] != string(set.GetUID()) {
		return false
	}
	setUID, _, _ := unstructured.NestedString(set.Object, "status", "publication", "uid")
	ids, _ := status["identities"].(map[string]any)
	if setUID != string(set.GetUID()) || len(ids) == 0 || status["matchedInstances"] != int64(len(ids)) {
		return false
	}
	if fixed, ok := pub["sourceDigest"].(string); ok {
		ns, _, _ := unstructured.NestedString(p.Object, "spec", "system", "source", "namespace")
		if len(ids) != 1 || fixed == "" || ids[ns] != fixed {
			return false
		}
	} else if digest, _ := ids[tenant].(string); digest == "" {
		return false
	}
	conditions, _ := status["conditions"].([]any)
	for _, raw := range conditions {
		cond, _ := raw.(map[string]any)
		if cond["type"] == "DataPlaneReady" {
			return cond["status"] == "True" && cond["observedGeneration"] == p.GetGeneration()
		}
	}
	return false
}
