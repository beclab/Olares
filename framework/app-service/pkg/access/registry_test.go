package access

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	runtimeSchema "k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
)

func testRegistry(t *testing.T) (Registry, *fake.Clientset, *dynamicfake.FakeDynamicClient) {
	k := fake.NewClientset()
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[runtimeSchema.GroupVersionResource]string{
		{Group: Group, Version: Version, Resource: "appcapabilitysets"}: "AppCapabilitySetList",
	})
	dc.PrependReactor("create", "*", func(a kt.Action) (bool, runtime.Object, error) {
		o := a.(kt.CreateAction).GetObject().(*unstructured.Unstructured)
		o.SetUID(types.UID("new-" + o.GetName()))
		return false, nil, nil
	})
	r := Registry{Client: k, Dynamic: dc}
	return r, k, dc
}

func (r Registry) create(ctx context.Context, plural string, want *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	created, err := r.resource(plural).Create(ctx, want, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
	if err != nil {
		return nil, err
	}
	if !Current(created, want.GetKind()) || created.GetName() != want.GetName() || !SameSpec(created, want) {
		return nil, fmt.Errorf("access object changed during creation")
	}
	return created, nil
}

func (r Registry) currentRequest(ctx context.Context, req *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	if !Current(req, "AppAccessRequest") {
		return nil, fmt.Errorf("missing request")
	}
	live, err := r.Read(ctx, "appaccessrequests", req.GetName())
	if err != nil {
		return nil, err
	}
	if !sameObject(live, req, "AppAccessRequest") || !SameSpec(live, req) {
		return nil, fmt.Errorf("request replaced")
	}
	return live, nil
}

func TestUnknownEndpointDoesNotWithdrawGrants(t *testing.T) {
	r, _, dc := testRegistry(t)
	gr := runtimeSchema.GroupResource{Group: Group, Resource: "appaccesspolicies"}
	name := "policy"
	for _, failure := range []error{
		apierrors.NewNotFound(gr, "different"),
		apierrors.NewNotFound(runtimeSchema.GroupResource{Resource: "services"}, name),
		apierrors.NewGenericServerResponse(404, "GET", gr, name, "not served", 0, true),
		apierrors.NewGenericServerResponse(404, "GET", gr, "", "not served", 0, false),
	} {
		dc.PrependReactor("get", gr.Resource, func(kt.Action) (bool, runtime.Object, error) { return true, nil, failure })
		_, err := r.Read(t.Context(), gr.Resource, name)
		require.ErrorIs(t, err, failure)
	}
	require.NoError(t, absent(apierrors.NewNotFound(gr, name), Group, gr.Resource, name))
}
