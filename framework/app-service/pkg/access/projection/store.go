package projection

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

const (
	namespaceKey = access.Group + "/mesh-namespace"
	ownerLabel   = access.Group + "/mesh-executor"
	maxWrites    = 32
)

var resources = map[string]schema.GroupVersionResource{
	"NetworkAuthentication": {Group: policyGroup, Version: "v1alpha1", Resource: "networkauthentications"},
	"Server":                {Group: policyGroup, Version: "v1beta3", Resource: "servers"},
	"HTTPRoute":             {Group: gatewayGroup, Version: "v1", Resource: "httproutes"},
	"MeshTLSAuthentication": {Group: policyGroup, Version: "v1alpha1", Resource: "meshtlsauthentications"},
	"AuthorizationPolicy":   {Group: policyGroup, Version: "v1alpha1", Resource: "authorizationpolicies"},
}

type Store struct {
	Client            dynamic.Interface
	Namespace         string
	UID, Installation types.UID
	// Check is a live read of namespace, executor and enrollment, also
	// performed on read-only passes before reporting convergence.
	Check    func(context.Context) error
	takeover bool
	// Inspect the verified inventory before any grants can be withdrawn.
	observe func(live, want meshObjects)
}

func (s Store) api(kind string) dynamic.ResourceInterface {
	return s.Client.Resource(resources[kind]).Namespace(s.Namespace)
}

func (s Store) bind(o *unstructured.Unstructured) {
	labels := o.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels[ownerLabel] = access.Executor
	o.SetLabels(labels)
	annotations := o.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[access.Installation] = string(s.Installation)
	annotations[namespaceKey] = string(s.UID)
	o.SetAnnotations(annotations)
}

func (s Store) inventory(ctx context.Context) (meshObjects, error) {
	live := meshObjects{}
	for _, kind := range slices.Sorted(maps.Keys(resources)) {
		list, err := s.api(kind).List(ctx, meta.ListOptions{LabelSelector: ownerLabel + "=" + access.Executor})
		if err != nil {
			return nil, err
		}
		if list.GetResourceVersion() == "" || list.GetContinue() != "" || list.GetRemainingItemCount() != nil && *list.GetRemainingItemCount() != 0 {
			return nil, fmt.Errorf("incomplete mesh inventory")
		}
		for i := range list.Items {
			o := &list.Items[i]
			if s.takeover && !s.keep(o, "") {
				continue
			}
			if o.GetNamespace() != s.Namespace || o.GetKind() != kind || o.GetAPIVersion() != resources[kind].GroupVersion().String() ||
				o.GetUID() == "" || o.GetResourceVersion() == "" || len(o.GetOwnerReferences()) != 0 || len(o.GetFinalizers()) != 0 ||
				o.GetLabels()[ownerLabel] != access.Executor || o.GetAnnotations()[namespaceKey] != string(s.UID) || o.GetAnnotations()[access.Installation] != string(s.Installation) {
				return nil, fmt.Errorf("foreign or unversioned mesh object")
			}
			live[kind+"/"+o.GetName()] = o
		}
	}
	return live, nil
}

func sameMesh(a, b *unstructured.Unstructured) bool {
	return a != nil && b != nil && a.GetDeletionTimestamp() == nil && a.GetAnnotations()[tenantAnnotation] == b.GetAnnotations()[tenantAnnotation] && reflect.DeepEqual(a.Object["spec"], b.Object["spec"])
}

// Apply never writes NetworkPolicies. Each layer must be read back in a later
// pass. Revoke the allow rule before changing any of its dependencies.
func (s Store) Apply(ctx context.Context, objects []unstructured.Unstructured) (bool, error) {
	if s.Namespace == "" || s.UID == "" || s.Installation == "" || s.Check == nil {
		return false, errors.New("missing mesh enrollment")
	}
	if err := s.Check(ctx); err != nil {
		return false, err
	}
	want := indexMesh(objects)
	if len(want) != len(objects) {
		return false, errors.New("duplicate mesh object")
	}
	for _, o := range want {
		gvr, known := resources[o.GetKind()]
		if !known || o.GetNamespace() != s.Namespace || o.GetName() == "" || o.GetAPIVersion() != gvr.GroupVersion().String() {
			return false, errors.New("invalid mesh scope")
		}
	}
	live, err := s.inventory(ctx)
	if err != nil {
		return false, err
	}
	if err = s.Check(ctx); err != nil {
		return false, err
	}
	if s.observe != nil {
		s.observe(live, want)
	}
	// Servers survive loss of every caller. A retired listener requires a
	// separate workload retirement, never a transient grant reconciliation.
	for _, kind := range []string{"AuthorizationPolicy", "HTTPRoute", "MeshTLSAuthentication", "NetworkAuthentication"} {
		removed := 0
		for _, key := range slices.Sorted(maps.Keys(live)) {
			o := live[key]
			if o.GetKind() != kind {
				continue
			}
			stable := sameMesh(o, want[key])
			if kind == "AuthorizationPolicy" {
				auth := "MeshTLSAuthentication/"
				if want["NetworkAuthentication/"+o.GetName()] != nil {
					auth = "NetworkAuthentication/"
				}
				for _, dependency := range []string{"HTTPRoute/", auth} {
					k := dependency + o.GetName()
					stable = stable && sameMesh(live[k], want[k])
				}
			}
			if stable {
				continue
			}
			if o.GetDeletionTimestamp() != nil {
				return false, nil
			}
			uid, rv := o.GetUID(), o.GetResourceVersion()
			if err = s.api(kind).Delete(ctx, o.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil {
				return false, err
			}
			removed++
			if removed >= maxWrites {
				return false, nil
			}
		}
		if removed > 0 {
			return false, nil
		}
	}
	for _, kind := range []string{"Server", "MeshTLSAuthentication", "NetworkAuthentication", "HTTPRoute", "AuthorizationPolicy"} {
		writes := 0
		for _, key := range slices.Sorted(maps.Keys(want)) {
			o := want[key]
			if o.GetKind() != kind || sameMesh(live[key], o) {
				continue
			}
			if curr := live[key]; curr != nil {
				if kind != "Server" || curr.GetDeletionTimestamp() != nil {
					return false, errors.New("unstable mesh dependency")
				}
				curr.Object["spec"] = o.Object["spec"]
				_, err = s.api(kind).Update(ctx, curr, meta.UpdateOptions{FieldValidation: meta.FieldValidationStrict})
			} else {
				next := o.DeepCopy()
				s.bind(next)
				_, err = s.api(kind).Create(ctx, next, meta.CreateOptions{FieldValidation: meta.FieldValidationStrict})
				if s.takeover && apierrors.IsAlreadyExists(err) {
					err = s.replaceLegacy(ctx, next)
				}
			}
			if err != nil {
				return false, err
			}
			writes++
			if writes >= maxWrites {
				return false, nil
			}
		}
		if writes > 0 {
			return false, nil
		}
	}
	return true, nil
}
