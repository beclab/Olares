package trafficpolicy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"maps"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"slices"
	"time"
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
		if err != nil || live.GetDeletionTimestamp() != nil || live.GetUID() == "" || live.GetGeneration() < 1 || live.GetAnnotations()[installation] != string(r.uid) || fmt.Sprintf("%x", sha256.Sum256(data)) != item.Entry.Hash {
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
	for _, name := range slices.Sorted(maps.Keys(plans)) {
		raw, err := json.Marshal(plans[name])
		if err != nil {
			return err
		}
		if err = r.record(ctx, k, "mesh-"+name, nil, map[string]string{"inventory": string(raw)}); err != nil {
			return err
		}
	}
	return nil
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
	if obj.GetUID() == "" || obj.GetDeletionTimestamp() != nil || sel == nil || len(sel.MatchLabels) == 0 || len(sel.MatchExpressions) > 0 || pod.Spec.ServiceAccountName == "" || pod.Spec.ServiceAccountName == "default" || pod.Spec.ServiceAccountName != t["serviceAccount"] {
		return l, fmt.Errorf("untrusted workload %s", name)
	}
	for key, v := range sel.MatchLabels {
		if v == "" || pod.Labels[key] != v {
			return l, fmt.Errorf("inconsistent workload selector")
		}
	}
	l.Workload, l.Selector = obj.GetUID(), sel.MatchLabels
	return l, nil
}

// Require the current account, namespace and the live generations of all
// mandatory grants before permitting the first activation probe.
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
			if phase != "Applied" || gen < 1 || gen != o.GetGeneration() {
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
