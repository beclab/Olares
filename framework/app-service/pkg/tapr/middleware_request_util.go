package tapr

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"

	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/serializer/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// CreateOrUpdateMiddlewareRequest is used for create or update a middleware request.
// The owner label lets the operator reject reads made for another tenant.
func CreateOrUpdateMiddlewareRequest(config *rest.Config, namespace, owner string, request []byte) (*unstructured.Unstructured, error) {
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	return createOrUpdateMiddlewareRequest(client, namespace, owner, request)
}

func createOrUpdateMiddlewareRequest(client dynamic.Interface, namespace, owner string, request []byte) (*unstructured.Unstructured, error) {
	mr, err := NewMiddlewareRequest(client)
	if err != nil {
		return nil, err
	}
	decoder := yaml.NewDecodingSerializer(unstructured.UnstructuredJSONScheme)
	obj := &unstructured.Unstructured{}
	_, _, err = decoder.Decode(request, &gvk, obj)
	if err != nil {
		return nil, err
	}

	if owner == "" || obj.GetNamespace() != namespace {
		return nil, fmt.Errorf("invalid middleware ownership")
	}
	labels := obj.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels[constants.ApplicationOwnerLabel] = owner
	obj.SetLabels(labels)

	ret, err := mr.Create(context.Background(), namespace, obj, metav1.CreateOptions{})
	if err != nil {
		if errors.IsAlreadyExists(err) {
			existing, err := mr.Get(context.Background(), obj.GetNamespace(), obj.GetName(), metav1.GetOptions{})
			if err != nil {
				return nil, err
			}
			prior := existing.GetLabels()[constants.ApplicationOwnerLabel]
			if existing.GetDeletionTimestamp() != nil || prior != "" && prior != owner || prior == "" && namespace != "user-system-"+owner {
				return nil, fmt.Errorf("middleware belongs to another owner")
			}
			for _, key := range []string{"app", "appNamespace", "middleware"} {
				before, _, _ := unstructured.NestedString(existing.Object, "spec", key)
				after, _, _ := unstructured.NestedString(obj.Object, "spec", key)
				if before == "" || before != after {
					return nil, fmt.Errorf("middleware target changed")
				}
			}
			obj.SetResourceVersion(existing.GetResourceVersion())
			ret, err = mr.Update(context.Background(), namespace, obj, metav1.UpdateOptions{})
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	return ret, nil
}

func deleteMiddlewareRequest(ctx context.Context, client dynamic.Interface, namespace string, name string) error {
	mr, err := NewMiddlewareRequest(client)
	if err != nil {
		return err
	}
	return mr.Delete(ctx, namespace, name, metav1.DeleteOptions{})
}

// DeleteMiddlewareRequest is used for delete a middleware request.
func DeleteMiddlewareRequest(ctx context.Context, config *rest.Config, namespace, name string) error {
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	return deleteMiddlewareRequest(ctx, client, namespace, name)
}
