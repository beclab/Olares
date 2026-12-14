package trafficpolicy

import (
	"fmt"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/stretchr/testify/require"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"
)

func TestWithdrawWithoutCatalog(t *testing.T) {
	ctx := t.Context()
	dc := systemPolicyAPI()
	const ns = "os-framework"
	deny := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: catalog.NamespaceDenyIngress, Namespace: ns, UID: "deny", ResourceVersion: "1", Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	grant := deny.DeepCopy()
	grant.Name = catalog.Prefix + "test"
	grant.Labels[catalog.PolicyClassLabel] = "mesh-authorization"
	grant.UID = "allow"
	grant.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{}}
	other := grant.DeepCopy()
	other.Name = "foreign"
	other.UID = "other"
	kube := fake.NewSimpleClientset(deny, grant, other)
	for _, kind := range []string{"AuthorizationPolicy", "Server"} {
		resource, err := frameworkmesh.Resource(kind)
		require.NoError(t, err)
		for _, name := range []string{"owned", "unproven"} {
			o := &unstructured.Unstructured{}
			o.SetGroupVersionKind(resource.GroupVersion().WithKind(kind))
			o.SetName(name)
			o.SetNamespace(ns)
			o.SetResourceVersion("1")
			labels := map[string]string{catalog.OwnerLabel: catalog.Owner}
			if name == "owned" {
				labels[frameworkmesh.MigratedLabel] = frameworkmesh.FrameworkRecord
			}
			o.SetLabels(labels)
			o.Object["spec"] = map[string]any{"accessPolicy": "all-unauthenticated"}
			_, err = dc.Resource(resource).Namespace(ns).Create(ctx, o, meta.CreateOptions{})
			require.NoError(t, err)
		}
	}
	outage := true
	dc.PrependReactor("delete", "authorizationpolicies", func(a ktest.Action) (bool, runtime.Object, error) {
		if outage {
			return true, nil, fmt.Errorf("offline")
		}
		return false, nil, nil
	})
	require.ErrorContains(t, WithdrawPlatform(ctx, kube, dc), "offline")
	policies := kube.NetworkingV1().NetworkPolicies(ns)
	_, err := policies.Get(ctx, grant.Name, meta.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))
	for _, name := range []string{deny.Name, other.Name} {
		_, err = policies.Get(ctx, name, meta.GetOptions{})
		require.NoError(t, err)
	}
	outage = false
	require.NoError(t, WithdrawPlatform(ctx, kube, dc))
	require.NoError(t, WithdrawPlatform(ctx, kube, dc))
	auth, _ := frameworkmesh.Resource("AuthorizationPolicy")
	_, err = dc.Resource(auth).Namespace(ns).Get(ctx, "owned", meta.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))
	_, err = dc.Resource(auth).Namespace(ns).Get(ctx, "unproven", meta.GetOptions{})
	require.NoError(t, err)
	servers, _ := frameworkmesh.Resource("Server")
	server, err := dc.Resource(servers).Namespace(ns).Get(ctx, "owned", meta.GetOptions{})
	require.NoError(t, err)
	mode, _, _ := unstructured.NestedString(server.Object, "spec", "accessPolicy")
	require.Equal(t, "deny", mode)
	kube = fake.NewSimpleClientset(grant)
	require.ErrorContains(t, closeTransport(ctx, kube), "isolation boundary")
	_, err = kube.NetworkingV1().NetworkPolicies(ns).Get(ctx, grant.Name, meta.GetOptions{})
	require.NoError(t, err)
}
