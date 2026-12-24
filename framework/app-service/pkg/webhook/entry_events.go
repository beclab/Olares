package webhook

import (
	"context"
	"maps"
	"reflect"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/metadata/metadatainformer"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"
)

// A single consumer serializes incremental updates and the audit. Both use
// live reads and resourceVersion preconditions on the shared handoff.
func (wh *Webhook) runEntryQueue(ctx context.Context, enabled bool, sync func(string) error) {
	q := workqueue.NewTypedRateLimitingQueue(workqueue.NewTypedItemExponentialFailureRateLimiter[string](time.Second, 5*time.Second))
	defer q.ShutDown()
	stop := context.AfterFunc(ctx, q.ShutDown)
	defer stop()
	q.Add("")
	if enabled {
		wh.watchEntries(ctx, func(ns string) {
			if access.ApplicationNamespace(ns) {
				q.AddAfter(ns, 150*time.Millisecond)
			}
		})
	}
	for ctx.Err() == nil {
		ns, done := q.Get()
		if done {
			return
		}
		err := sync(ns)
		if ns != "" && err != nil && q.NumRequeues(ns) < 3 {
			q.AddRateLimited(ns)
		} else {
			q.Forget(ns)
			if err != nil && err != routecontrol.ErrEntryPending && ctx.Err() == nil {
				klog.ErrorS(err, "Access handoff pending", "namespace", ns)
			}
		}
		if ns == "" {
			q.AddAfter("", 30*time.Second)
		}
		q.Done(ns)
	}
}

const entryBackendIndex = "entryBackend"

func entryBackend(obj any) ([]string, error) {
	r := obj.(*unstructured.Unstructured)
	ns, _, _ := unstructured.NestedString(r.Object, "spec", "upstream", "serviceNamespace")
	if ns == "" {
		ns = r.GetNamespace()
	}
	return []string{ns}, nil
}

func eventMeta(obj any) metav1.Object {
	if tombstone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = tombstone.Obj
	}
	o, _ := obj.(metav1.Object)
	return o
}

// Cache only route declarations and dependency metadata. A shared subchart
// can run in a different namespace from the registry that owns its grant.
func (wh *Webhook) watchEntries(ctx context.Context, enqueue func(string)) {
	registries := dynamicinformer.NewFilteredDynamicInformer(wh.allocationClient, srr.GroupVersion.WithResource("sharedrouteregistries"), "", 0,
		cache.Indexers{entryBackendIndex: entryBackend, cache.NamespaceIndex: cache.MetaNamespaceIndexFunc},
		func(o *metav1.ListOptions) {
			o.LabelSelector = routecontrol.ManagedByLabel + "=" + routecontrol.ManagedByValue
		}).Informer()
	start := func(inf cache.SharedIndexInformer, notify func(metav1.Object), status bool) {
		send := func(obj any) {
			if m := eventMeta(obj); m != nil {
				notify(m)
			}
		}
		if err := inf.SetTransform(func(obj any) (any, error) {
			if m := eventMeta(obj); m != nil {
				m.SetManagedFields(nil)
				if status {
					m.SetAnnotations(nil)
				}
			}
			return obj, nil
		}); err != nil {
			klog.ErrorS(err, "Entry watch transform unavailable")
			return
		}
		_, err := inf.AddEventHandler(cache.ResourceEventHandlerDetailedFuncs{
			AddFunc: func(obj any, initial bool) {
				if initial {
					// The startup audit covers existing routes. Close the race
					// with its list only for registries not yet published.
					if inf != registries {
						return
					}
					name, _, _ := unstructured.NestedString(obj.(*unstructured.Unstructured).Object, "status", "httpRouteName")
					if name != "" {
						return
					}
				}
				send(obj)
			},
			DeleteFunc: send,
			UpdateFunc: func(old, next any) {
				a, b := eventMeta(old), eventMeta(next)
				if a.GetResourceVersion() == b.GetResourceVersion() {
					return
				}
				if status || a.GetGeneration() != b.GetGeneration() || a.GetUID() != b.GetUID() ||
					!maps.Equal(a.GetLabels(), b.GetLabels()) || !maps.Equal(a.GetAnnotations(), b.GetAnnotations()) ||
					!reflect.DeepEqual(a.GetOwnerReferences(), b.GetOwnerReferences()) || !a.GetDeletionTimestamp().Equal(b.GetDeletionTimestamp()) {
					notify(b)
				}
			},
		})
		if err != nil {
			klog.ErrorS(err, "Entry watch unavailable")
			return
		}
		go inf.RunWithContext(ctx)
	}
	start(registries, func(o metav1.Object) { enqueue(o.GetNamespace()) }, false)
	metadata := func(gvr schema.GroupVersionResource, ns string) cache.SharedIndexInformer {
		return metadatainformer.NewFilteredMetadataInformer(wh.metadataClient, gvr, ns, 0, nil, nil).Informer()
	}
	for _, resource := range []schema.GroupVersionResource{
		core.SchemeGroupVersion.WithResource("services"),
		core.SchemeGroupVersion.WithResource("pods"),
		core.SchemeGroupVersion.WithResource("namespaces"),
		discovery.SchemeGroupVersion.WithResource("endpointslices"),
		net.SchemeGroupVersion.WithResource("networkpolicies"),
	} {
		start(metadata(resource, ""), func(o metav1.Object) {
			ns := o.GetNamespace()
			if ns == "" {
				ns = o.GetName()
			}
			matches, _ := registries.GetIndexer().ByIndex(entryBackendIndex, ns)
			for _, obj := range matches {
				enqueue(obj.(*unstructured.Unstructured).GetNamespace())
			}
			if resource.Resource == "namespaces" {
				if sources, _ := registries.GetIndexer().ByIndex(cache.NamespaceIndex, ns); len(sources) > 0 {
					enqueue(ns)
				}
			}
		}, resource.Resource == "pods" || resource.Resource == "endpointslices")
	}
	grants := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1beta1", Resource: "referencegrants"}
	start(metadata(grants, frameworkNS), func(o metav1.Object) {
		for _, prefix := range []string{"entry-auth-", "entry-jwks-"} {
			if ns, ok := strings.CutPrefix(o.GetName(), prefix); ok {
				enqueue(ns)
			}
		}
	}, true)
}
