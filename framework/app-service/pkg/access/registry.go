package access

import (
	"context"
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	runtimeSchema "k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// Registry reads canonical Kubernetes objects and updates their status by resourceVersion.
type Registry struct {
	Client  kubernetes.Interface
	Dynamic dynamic.Interface
}

func (r Registry) resource(plural string) dynamic.ResourceInterface {
	return r.Dynamic.Resource(runtimeSchema.GroupVersionResource{Group: Group, Version: Version, Resource: plural}).Namespace(Namespace)
}

// MissingObject distinguishes a missing named object from an unavailable API. Only accept the
// structured response for the requested resource and object.
func MissingObject(err error, group, plural, name string) bool {
	var status apierrors.APIStatus
	if !apierrors.IsNotFound(err) || !errors.As(err, &status) || apierrors.HasStatusCause(err, metav1.CauseTypeUnexpectedServerResponse) {
		return false
	}
	details := status.Status().Details
	return details != nil && details.Group == group && details.Kind == plural && details.Name == name && name != ""
}

// Read returns nil only for an authoritative NotFound.
func (r Registry) Read(ctx context.Context, plural, name string) (*unstructured.Unstructured, error) {
	obj, err := r.resource(plural).Get(ctx, name, metav1.GetOptions{})
	if MissingObject(err, Group, plural, name) {
		return nil, nil
	}
	return obj, err
}

func stringAt(o *unstructured.Unstructured, path ...string) string {
	v, _, _ := unstructured.NestedString(o.Object, path...)
	return v
}

// status writes use the resourceVersion from the corresponding read. Admission
// separates the decision from the single policy assignment.
func (r Registry) status(ctx context.Context, plural string, o *unstructured.Unstructured, key string, value map[string]any) (*unstructured.Unstructured, error) {
	if o == nil || o.GetResourceVersion() == "" || o.GetUID() == "" || o.GetDeletionTimestamp() != nil {
		return nil, errors.New("status requires a current versioned object")
	}
	next := o.DeepCopy()
	if err := unstructured.SetNestedMap(next.Object, value, "status", key); err != nil {
		return nil, err
	}
	return r.resource(plural).UpdateStatus(ctx, next, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
}

func publishedUID(o *unstructured.Unstructured) types.UID {
	if o == nil {
		return ""
	}
	return types.UID(stringAt(o, "status", "publication", "uid"))
}

func Published(o *unstructured.Unstructured) bool {
	return o != nil && o.GetUID() != "" && publishedUID(o) == o.GetUID()
}
