package trafficpolicy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type declaration struct {
	Entry struct {
		Hash   string
		Core   bool
		Schema int
	}
	Object unstructured.Unstructured
}
type registration struct {
	Namespace string
	UID       types.UID
	Listeners []listener
	Sources   map[string]types.UID
	Pins      []pin
}
type listener struct {
	Namespace string
	Workload  types.UID
	Port      int32
	Selector  map[string]string
}
type pin struct {
	Kind, Name, Hash string
	UID              types.UID
}

func decodeBundle(raw []byte) (map[string]declaration, error) {
	var items map[string]declaration
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return nil, fmt.Errorf("invalid receiver catalog")
	}
	for key, item := range items {
		o := item.Object
		if item.Entry.Schema != 2 || o.GetAPIVersion() != "access.olares.io/v1alpha1" || o.GetNamespace() != Namespace || o.GetName() == "" || key != o.GetKind()+"/"+o.GetName() || o.GetKind() != "AppCapabilitySet" && o.GetKind() != "AppAccessPolicy" {
			return nil, fmt.Errorf("unexpected declaration %s", key)
		}
	}
	return items, nil
}

func (r *Rollout) PublishReceivers(ctx context.Context, k kubernetes.Interface, d dynamic.Interface) error {
	items, err := decodeBundle(r.bundle)
	if err != nil {
		return err
	}
	plans := map[string]*registration{}
	for _, key := range slices.Sorted(maps.Keys(items)) {
		item := items[key]
		o := item.Object
		target := o
		plural := "appcapabilitysets"
		if o.GetKind() == "AppAccessPolicy" {
			plural = "appaccesspolicies"
			name, _, _ := unstructured.NestedString(o.Object, "spec", "system", "targetRef")
			target = items["AppCapabilitySet/"+name].Object
		}
		ns, _, _ := unstructured.NestedString(target.Object, "spec", "target", "namespace")
		if (ns != framework && ns != "os-protected") || r.sources[ns] == "" || r.uid == "" {
			return fmt.Errorf("unknown receiver namespace for %s", key)
		}
		gvr := schema.GroupVersionResource{Group: "access.olares.io", Version: "v1alpha1", Resource: plural}
		live, err := d.Resource(gvr).Namespace(Namespace).Get(ctx, o.GetName(), meta.GetOptions{})
		if err != nil {
			return err
		}
		data, err := json.Marshal(live.Object["spec"])
		if err != nil || !helmOwned(live, Chart, Namespace) || live.GetDeletionTimestamp() != nil || live.GetUID() == "" || live.GetGeneration() < 1 || live.GetAnnotations()[installation] != string(r.uid) || fmt.Sprintf("%x", sha256.Sum256(data)) != item.Entry.Hash {
			return fmt.Errorf("declaration changed: %s", key)
		}
		plan := plans[ns]
		if plan == nil {
			plan = &registration{Namespace: ns, UID: r.sources[ns], Sources: r.sources}
			plans[ns] = plan
		}
		plan.Pins = append(plan.Pins, pin{o.GetKind(), o.GetName(), item.Entry.Hash, live.GetUID()})
		if o.GetKind() == "AppCapabilitySet" {
			l, err := receiverListener(ctx, k, ns, live)
			if err != nil {
				return fmt.Errorf("receiver %s: %w", key, err)
			}
			if !slices.ContainsFunc(plan.Listeners, func(x listener) bool { return x.Workload == l.Workload && x.Port == l.Port }) {
				plan.Listeners = append(plan.Listeners, l)
				if ns == framework && l.Selector["tier"] == "app-service" && l.Port == 6755 {
					l.Port = 8444
					plan.Listeners = append(plan.Listeners, l)
				}
			}
		}
	}
	projections := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(plans)) {
		raw, err := json.Marshal(plans[name])
		if err != nil {
			return err
		}
		if err = r.publishPlan(ctx, k, plans[name], string(raw)); err != nil {
			return err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(raw))
		for _, pin := range plans[name].Pins {
			if pin.Kind == "AppAccessPolicy" {
				projections[pin.Name] = digest
			}
		}
	}
	r.projections = projections
	return nil
}

// Only refresh a plan after every declaration and workload has been verified.
func (r *Rollout) publishPlan(ctx context.Context, k kubernetes.Interface, next *registration, raw string) error {
	api := k.CoreV1().ConfigMaps(Namespace)
	name := "mesh-" + next.Namespace
	cm, err := api.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return r.record(ctx, k, name, nil, map[string]string{"inventory": raw})
	}
	if err != nil {
		return err
	}
	var old registration
	if cm.DeletionTimestamp != nil || cm.Annotations[installation] != string(r.uid) || cm.Annotations["meta.helm.sh/release-name"] != "" || len(cm.OwnerReferences) != 0 || len(cm.BinaryData) != 0 || len(cm.Data) != 1 || json.Unmarshal([]byte(cm.Data["inventory"]), &old) != nil || old.Namespace != next.Namespace || old.UID != next.UID {
		return fmt.Errorf("foreign receiver plan %s", name)
	}
	for ns, uid := range next.Sources {
		if prior, ok := old.Sources[ns]; ok && prior != uid {
			return fmt.Errorf("source namespace changed: %s", ns)
		}
	}
	if cm.Data["inventory"] == raw {
		return nil
	}
	cm.Data["inventory"] = raw
	_, err = api.Update(ctx, cm, meta.UpdateOptions{})
	return err
}

func helmOwned(obj meta.Object, name, namespace string) bool {
	a := obj.GetAnnotations()
	return a["meta.helm.sh/release-name"] == name && a["meta.helm.sh/release-namespace"] == namespace && obj.GetLabels()["app.kubernetes.io/managed-by"] == "Helm"
}

func receiverListener(ctx context.Context, k kubernetes.Interface, ns string, o *unstructured.Unstructured) (listener, error) {
	l := listener{Namespace: ns}
	t, _, _ := unstructured.NestedMap(o.Object, "spec", "target")
	kind, _, _ := unstructured.NestedString(t, "workloadRef", "kind")
	name, _, _ := unstructured.NestedString(t, "workloadRef", "name")
	port, _, _ := unstructured.NestedInt64(t, "targetPort")
	if name == "" || port < 1 || port > 65535 {
		return l, fmt.Errorf("invalid listener")
	}
	l.Port = int32(port)
	var sel *meta.LabelSelector
	var pod core.PodTemplateSpec
	var obj meta.Object
	switch kind {
	case "Deployment":
		w, e := k.AppsV1().Deployments(ns).Get(ctx, name, meta.GetOptions{})
		if e != nil {
			return l, e
		}
		obj, sel, pod = w, w.Spec.Selector, w.Spec.Template
	case "DaemonSet":
		w, e := k.AppsV1().DaemonSets(ns).Get(ctx, name, meta.GetOptions{})
		if e != nil {
			return l, e
		}
		obj, sel, pod = w, w.Spec.Selector, w.Spec.Template
	case "StatefulSet":
		w, e := k.AppsV1().StatefulSets(ns).Get(ctx, name, meta.GetOptions{})
		if e != nil {
			return l, e
		}
		obj, sel, pod = w, w.Spec.Selector, w.Spec.Template
	default:
		return l, fmt.Errorf("invalid workload")
	}
	ref := fmt.Sprintf("%s %s/%s", kind, ns, name)
	switch {
	case !helmOwned(obj, framework, framework):
		return l, fmt.Errorf("%s: expected Helm owner %s/%s", ref, framework, framework)
	case obj.GetUID() == "":
		return l, fmt.Errorf("%s: missing UID", ref)
	case obj.GetDeletionTimestamp() != nil:
		return l, fmt.Errorf("%s: workload is deleting", ref)
	case sel == nil || len(sel.MatchLabels) == 0 || len(sel.MatchExpressions) > 0:
		return l, fmt.Errorf("%s: expected a non-empty matchLabels-only selector", ref)
	}
	want, _, _ := unstructured.NestedString(t, "serviceAccount")
	if got := pod.Spec.ServiceAccountName; got == "" || got == "default" || got != want {
		return l, fmt.Errorf("%s: serviceAccountName %q, expected %q", ref, got, want)
	}
	for key, v := range sel.MatchLabels {
		if v == "" || pod.Labels[key] != v {
			return l, fmt.Errorf("%s: selector %q does not match the pod template", ref, key)
		}
	}
	l.Workload, l.Selector = obj.GetUID(), sel.MatchLabels
	return l, nil
}

// Require the current account, namespace and the live generations of all
// mandatory grants before permitting the first activation probe.
// Upgrade must prove the same core grants as first install before retiring credentials.
func (r *Rollout) WaitForUpgradeReceivers(ctx context.Context, c client.Reader) error {
	return r.WaitForFirstTenant(ctx, c, strings.TrimPrefix(r.userSpace, "user-space-"))
}

func (r *Rollout) WaitForFirstTenant(ctx context.Context, c client.Reader, user string) error {
	items, err := decodeBundle(r.bundle)
	if err != nil {
		return err
	}
	ns := "user-space-" + user
	if r.sources[ns] == "" || r.owner == "" || r.uid == "" {
		return fmt.Errorf("missing tenant enrollment")
	}
	var pending string
	err = wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
		var space core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: ns}, &space); err != nil {
			return false, err
		}
		account := new(unstructured.Unstructured)
		account.SetGroupVersionKind(users.GroupVersion().WithKind("User"))
		if err := c.Get(ctx, client.ObjectKey{Name: user}, account); err != nil {
			return false, err
		}
		if space.DeletionTimestamp != nil || space.UID != r.sources[ns] || space.Annotations[installation] != string(r.uid) || account.GetDeletionTimestamp() != nil || account.GetUID() != r.owner {
			return false, fmt.Errorf("initial tenant changed")
		}
		for _, key := range slices.Sorted(maps.Keys(items)) {
			item := items[key]
			if !item.Entry.Core || item.Object.GetKind() != "AppAccessPolicy" {
				continue
			}
			o := new(unstructured.Unstructured)
			o.SetGroupVersionKind(item.Object.GroupVersionKind())
			if err := c.Get(ctx, client.ObjectKeyFromObject(&item.Object), o); err != nil {
				return false, err
			}
			phase, _, _ := unstructured.NestedString(o.Object, "status", "phase")
			gen, _, _ := unstructured.NestedInt64(o.Object, "status", "observedGeneration")
			raw, _ := json.Marshal(o.Object["spec"])
			if o.GetDeletionTimestamp() != nil || o.GetAnnotations()[installation] != string(r.uid) || fmt.Sprintf("%x", sha256.Sum256(raw)) != item.Entry.Hash {
				return false, fmt.Errorf("changed system policy %s", key)
			}
			projection, _, _ := unstructured.NestedString(o.Object, "status", "observedProjection")
			if phase != "Applied" || gen < 1 || gen != o.GetGeneration() || projection == "" || projection != r.projections[o.GetName()] {
				pending = key
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("waiting for %s: %w", pending, err)
	}
	return nil
}
