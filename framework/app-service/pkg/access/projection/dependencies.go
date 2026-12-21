package projection

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const auditInterval = 30 * time.Second

// Index only names and UIDs. A receiver is the minimum safe projection unit:
// independent policies may contribute identities to the same route.
type receiverInputs struct {
	sets, policies, requests map[string]types.UID
	spaces                   sets.Set[string]
}

type dependencyIndex struct {
	targets map[string]*receiverInputs
	byInput map[reconcile.Request]sets.Set[string]
}

func meshKey(ns, name string) reconcile.Request {
	return reconcile.Request{NamespacedName: types.NamespacedName{Namespace: ns, Name: name}}
}

func projectionEvent(ns string) event.GenericEvent {
	return event.GenericEvent{Object: &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: access.Executor}}}
}

func (idx *dependencyIndex) link(ns, key, dest string) {
	input := meshKey(ns, key)
	if idx.byInput[input] == nil {
		idx.byInput[input] = sets.New[string]()
	}
	idx.byInput[input].Insert(dest)
}

func dependencyField(obj *unstructured.Unstructured, path ...string) string {
	value, _, _ := unstructured.NestedString(obj.Object, path...)
	return value
}

func buildDependencies(fences map[string]access.Fence, catalog access.Catalog) *dependencyIndex {
	idx := &dependencyIndex{map[string]*receiverInputs{}, map[reconcile.Request]sets.Set[string]{}}
	for ns := range fences {
		idx.targets[ns] = &receiverInputs{map[string]types.UID{}, map[string]types.UID{}, map[string]types.UID{}, sets.New(ns)}
	}
	destinations := map[string]string{}
	for name, set := range catalog.Sets {
		ns := dependencyField(set, "spec", "target", "namespace")
		target := idx.targets[ns]
		if target == nil {
			continue
		}
		destinations[name] = ns
		target.sets[name] = set.GetUID()
		idx.link(access.Namespace, "AppCapabilitySet/"+name, ns)
		idx.link(ns, "workloads", ns)
		idx.link(ns, "service/"+dependencyField(set, "spec", "target", "service"), ns)
		idx.link(ns, "account/"+dependencyField(set, "spec", "target", "serviceAccount"), ns)
	}
	for name, p := range catalog.Policies {
		sourceObj := p
		path := []string{"spec", "system"}
		ref := dependencyField(p, "spec", "requestRef")
		if ref != "" {
			sourceObj = catalog.Requests[ref]
			if sourceObj == nil {
				continue
			}
			path = []string{"spec"}
		}
		dest := destinations[dependencyField(sourceObj, append(path, "targetRef")...)]
		target := idx.targets[dest]
		if target == nil {
			continue
		}
		target.policies[name] = p.GetUID()
		idx.link(access.Namespace, "AppAccessPolicy/"+name, dest)
		if ref != "" {
			target.requests[ref] = sourceObj.GetUID()
			idx.link(access.Namespace, "AppAccessRequest/"+ref, dest)
		}
		src := func(field string) string { return dependencyField(sourceObj, append(path, "source", field)...) }
		add := func(ns string) {
			if _, ok := fences[ns]; !ok {
				return
			}
			target.spaces.Insert(ns)
			idx.link(ns, "workloads", dest)
			idx.link(ns, "account/"+src("serviceAccount"), dest)
			idx.link("", "app/"+app.AppResourceName(src("application"), ns), dest)
		}
		if ns := src("namespace"); ns != "" {
			add(ns)
		} else if src("namespaceType") == "UserSpace" {
			// Include future callers even if no workload is running yet.
			for ns := range fences {
				if strings.HasPrefix(ns, "user-space-") {
					add(ns)
				}
			}
		}
	}
	return idx
}

// A single key serializes index replacement. Repeated catalog events cannot
// push the audit deadline forward. A failing receiver retries independently.
func (c *runtimeController) refresh(ctx context.Context, a access.Authority) (reconcile.Result, error) {
	catalog, err := c.registry.Catalog(ctx)
	if err != nil {
		return reconcile.Result{}, err
	}
	next := buildDependencies(a.Fences, catalog)
	old := c.index.Swap(next)
	full := old == nil || !time.Now().Before(c.nextAudit)
	for ns, t := range next.targets {
		if !full && reflect.DeepEqual(old.targets[ns], t) {
			continue
		}
		select {
		case c.dispatch <- projectionEvent(ns):
		case <-ctx.Done():
			c.nextAudit = time.Time{}
			return reconcile.Result{}, ctx.Err()
		}
	}
	if full {
		c.nextAudit = time.Now().Add(auditInterval)
	}
	return reconcile.Result{RequeueAfter: max(time.Millisecond, time.Until(c.nextAudit))}, nil
}

func (c *runtimeController) route(kind string, obj client.Object) []reconcile.Request {
	idx := c.index.Load()
	refresh := meshKey("", access.Executor)
	if idx == nil {
		return []reconcile.Request{refresh}
	}
	ns, name := obj.GetNamespace(), obj.GetName()
	lookup := func(ns, key string) []reconcile.Request {
		targets := idx.byInput[meshKey(ns, key)]
		result := make([]reconcile.Request, 0, len(targets))
		for dest := range targets {
			result = append(result, meshKey(dest, access.Executor))
		}
		return result
	}
	switch kind {
	case "AppAccessPolicy", "AppCapabilitySet", "AppAccessRequest":
		// Route existing withdrawals immediately, even during a failed refresh.
		keys := lookup(ns, kind+"/"+name)
		// All references are immutable. An existing policy's desiredState
		// or a request's issuance phase cannot change the dependency graph.
		if len(keys) == 1 && obj.GetDeletionTimestamp() == nil && obj.GetUID() != "" {
			t := idx.targets[keys[0].Namespace]
			var uid types.UID
			switch kind {
			case "AppAccessPolicy":
				uid = t.policies[name]
			case "AppCapabilitySet":
				uid = t.sets[name]
			case "AppAccessRequest":
				uid = t.requests[name]
			}
			if uid == obj.GetUID() {
				return keys
			}
		}
		return append(keys, refresh)
	case "Application":
		return lookup("", "app/"+name)
	case "ServiceAccount":
		return lookup(ns, "account/"+name)
	case "Service":
		return lookup(ns, "service/"+name)
	case "EndpointSlice":
		return lookup(ns, "service/"+obj.GetLabels()[discovery.LabelServiceName])
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Pod":
		return lookup(ns, "workloads")
	case "NetworkPolicy":
		keys := lookup(ns, "workloads")
		if !idx.byInput[meshKey(ns, "workloads")].Has(ns) {
			keys = append(keys, meshKey(ns, access.Executor))
		}
		return keys
	default:
		return []reconcile.Request{meshKey(ns, access.Executor)}
	}
}

func (t *receiverInputs) scope(all map[string]access.Fence) map[string]access.Fence {
	fences := make(map[string]access.Fence, len(t.spaces))
	for ns := range t.spaces {
		if f, ok := all[ns]; ok {
			fences[ns] = f
		}
	}
	return fences
}

var errStaleBinding = errors.New("stale catalog binding")

// Re-read every contributing object, including aliases for the same port.
// A cache miss, replacement or partial read never authorizes pruning.
func (t *receiverInputs) read(ctx context.Context, r access.Registry) (access.Catalog, error) {
	read := func(resource string, refs map[string]types.UID) (map[string]*unstructured.Unstructured, error) {
		values := make(map[string]*unstructured.Unstructured, len(refs))
		for name, uid := range refs {
			obj, err := r.Read(ctx, resource, name)
			if err != nil {
				return nil, err
			}
			if obj == nil || uid == "" || obj.GetUID() != uid || obj.GetDeletionTimestamp() != nil {
				return nil, fmt.Errorf("%w for %s/%s", errStaleBinding, resource, name)
			}
			values[name] = obj
		}
		return values, nil
	}
	var c access.Catalog
	var err error
	if c.Sets, err = read("appcapabilitysets", t.sets); err != nil {
		return c, err
	}
	if c.Policies, err = read("appaccesspolicies", t.policies); err != nil {
		return c, err
	}
	c.Requests, err = read("appaccessrequests", t.requests)
	return c, err
}
