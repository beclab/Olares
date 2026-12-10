package utils

import (
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestFirstWizardEnrollmentAndReadiness(t *testing.T) {
	ctx := t.Context()
	first := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-alice", UID: "first"}}
	second := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-bob", UID: "second"}}
	kube := fake.NewSimpleClientset(first, second)
	for i := 0; i < 2; i++ {
		require.NoError(t, enrollFirstWizard(ctx, kube, first.Name))
	}
	if err := enrollFirstWizard(ctx, kube, second.Name); err == nil {
		t.Fatal("second namespace acquired the first-user enrollment")
	}
	rb, err := kube.RbacV1().RoleBindings(first.Name).Get(ctx, catalog.WizardEnrollment, meta.GetOptions{})
	if err != nil || len(rb.Subjects) != 1 || rb.Subjects[0].Name != catalog.Owner || rb.Subjects[0].Namespace != "kube-system" {
		t.Fatal(rb, err)
	}
	if list, err := kube.RbacV1().RoleBindings(second.Name).List(ctx, meta.ListOptions{}); err != nil || len(list.Items) != 0 {
		t.Fatal(list, err)
	}
	svc := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "wizard", Namespace: first.Name, UID: "service", Labels: map[string]string{catalog.OwnerLabel: "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": "wizard", "meta.helm.sh/release-namespace": first.Name}}, Spec: core.ServiceSpec{Type: core.ServiceTypeNodePort, Selector: map[string]string{"app": "wizard"}, Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: 80, TargetPort: intstr.FromInt32(80), NodePort: 30180}}}}
	if _, err := kube.CoreV1().Services(first.Name).Create(ctx, svc, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	check := func(want bool) {
		t.Helper()
		got, err := observation.Wizard(ctx, kube, dc, first.Name)
		if err != nil || got != want {
			t.Fatalf("ready %t, want %t: %v", got, want, err)
		}
	}
	check(false)
	for _, o := range fm.WizardObjects(first.Name) {
		o.SetLabels(map[string]string{catalog.OwnerLabel: catalog.Owner, fm.MigratedLabel: catalog.WizardEnrollment})
		o.SetOwnerReferences([]meta.OwnerReference{catalog.WizardServiceOwner(svc)})
		gvr, _ := fm.Resource(o.GetKind())
		if _, err := dc.Resource(gvr).Namespace(first.Name).Create(ctx, &o, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	in := catalog.WizardIngress(first.Name)
	in.Name = catalog.Prefix + in.Name
	if _, err := kube.NetworkingV1().NetworkPolicies(first.Name).Create(ctx, &in, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(false) // The API objects exist; Linkerd has not accepted the route.
	gvr, _ := fm.Resource("HTTPRoute")
	routes := dc.Resource(gvr).Namespace(first.Name)
	route, err := routes.Get(ctx, "wizard-browser", meta.GetOptions{})
	require.NoError(t, err)
	route.SetGeneration(2)
	accept := func(generation int64) {
		t.Helper()
		parents := []any{map[string]any{"controllerName": "linkerd.io/policy-controller", "parentRef": map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "wizard-http"}, "conditions": []any{map[string]any{"type": "Accepted", "status": "True", "observedGeneration": generation}}}}
		require.NoError(t, unstructured.SetNestedSlice(route.Object, parents, "status", "parents"))
		if _, err := routes.Update(ctx, route, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	accept(1)
	check(false)
	accept(2)
	check(true)
	route.SetAnnotations(map[string]string{"meta.helm.sh/release-name": "wizard"})
	if _, err := routes.Update(ctx, route, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(false)
	route.SetAnnotations(nil)
	if _, err := routes.Update(ctx, route, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	gvr, _ = fm.Resource("AuthorizationPolicy")
	policies := dc.Resource(gvr).Namespace(first.Name)
	auth, err := policies.Get(ctx, "wizard-browser", meta.GetOptions{})
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedField(auth.Object, "other", "spec", "targetRef", "name"))
	if _, err := policies.Update(ctx, auth, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(false)
}
