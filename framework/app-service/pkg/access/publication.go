package access

import (
	"context"
	"fmt"
	"reflect"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// PublishSet binds a reviewed set to an independently registered receiver.
// A new object with the same name needs a new registration. The controller
// supplies its synchronized catalog, never an inventory from a client request.
func (r Registry) PublishSet(ctx context.Context, c Catalog, approved *unstructured.Unstructured, target Receiver) (*unstructured.Unstructured, error) {
	if !Current(approved, setKind) || approved.GetGeneration() <= 0 || !declared(approved) || target.registration(approved) != nil {
		return nil, fmt.Errorf("unverified capability registration")
	}
	name := approved.GetName()
	set, err := r.Read(ctx, "appcapabilitysets", name)
	if err != nil {
		return nil, err
	}
	observed := c.Sets[name]
	if !sameObject(set, approved, setKind) || !sameObject(set, observed, setKind) || set.GetResourceVersion() == "" ||
		set.GetResourceVersion() != observed.GetResourceVersion() || set.GetGeneration() != approved.GetGeneration() || !SameSpec(set, approved) {
		return nil, fmt.Errorf("capability set changed")
	}
	if err := c.CheckSources(set, target); err != nil {
		return nil, err
	}
	ns, err := r.Client.CoreV1().Namespaces().Get(ctx, target.Namespace, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if ns.UID != target.NamespaceUID || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive {
		return nil, fmt.Errorf("receiver namespace changed")
	}
	live, err := r.Receiver(ctx, set, ns.UID)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(live.Pin(), target.Pin()) {
		return nil, fmt.Errorf("receiver changed")
	}
	if _, ok, err := unstructured.NestedFieldNoCopy(set.Object, "status", "publication"); ok || err != nil {
		prior, err := PublishedReceiver(set)
		if err != nil || !reflect.DeepEqual(prior.Pin(), live.Pin()) {
			return nil, fmt.Errorf("published receiver changed")
		}
		return set, nil
	}
	value := map[string]any{"uid": string(set.GetUID()), "receiver": live.Pin()}
	return r.status(ctx, "appcapabilitysets", set, "publication", value)
}
