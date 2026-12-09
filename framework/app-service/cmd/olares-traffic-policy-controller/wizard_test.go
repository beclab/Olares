package main

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func verifyWizardCutover(t *testing.T, ctx context.Context, cfg *rest.Config, c client.Client, ns *core.Namespace) {
	t.Helper()
	root := "../../../app-gateway/.olares/config/cluster/crds"
	paths := []string{}
	for _, file := range []string{"servers.policy.linkerd.io.yaml", "httproutes.gateway.networking.k8s.io.yaml", "authorizationpolicies.policy.linkerd.io.yaml"} {
		paths = append(paths, filepath.Join(root, file))
	}
	if _, err := envtest.InstallCRDs(cfg, envtest.CRDInstallOptions{Paths: paths, ErrorIfPathMissing: true}); err != nil {
		t.Fatal(err)
	}
	role := &rbac.Role{ObjectMeta: meta.ObjectMeta{Name: catalog.WizardEnrollment, Namespace: ns.Name}, Rules: fm.WizardRoleRules()}
	binding := &rbac.RoleBinding{ObjectMeta: role.ObjectMeta, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: role.Name}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: "kube-system", Name: catalog.Owner}}}
	record := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: catalog.WizardEnrollment, Namespace: "kube-system", Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Immutable: ptr.To(true), Data: map[string]string{"namespace": ns.Name, "namespaceUID": string(ns.UID)}}
	member := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-wizardmember"}}
	wizard := func(ns, release string) *core.Service {
		return &core.Service{ObjectMeta: meta.ObjectMeta{Name: "wizard", Namespace: ns, Labels: map[string]string{catalog.OwnerLabel: "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": release, "meta.helm.sh/release-namespace": ns}}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": "wizard"}, Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: 80, TargetPort: intstr.FromInt32(80)}}}}
	}
	first := wizard(ns.Name, "wizard")
	first.Spec.Type = core.ServiceTypeNodePort
	first.Spec.Ports[0].NodePort = 30180
	for _, obj := range []client.Object{member, wizard(member.Name, "wizard-wizardmember"), role, binding, record, first} {
		if err := c.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	check := func(namespace string, want bool) (bool, error) {
		p := &netv1.NetworkPolicy{}
		err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: catalog.Prefix + catalog.WizardPolicy}, p)
		if client.IgnoreNotFound(err) != nil {
			return false, err
		}
		if (err == nil) != want {
			return false, nil
		}
		if want && (p.Labels[catalog.OwnerLabel] != catalog.Owner || !reflect.DeepEqual(p.Spec, catalog.WizardIngress(namespace).Spec)) {
			return false, nil
		}
		for _, expected := range fm.WizardObjects(namespace) {
			got := &unstructured.Unstructured{}
			got.SetGroupVersionKind(expected.GroupVersionKind())
			err = c.Get(ctx, client.ObjectKeyFromObject(&expected), got)
			if client.IgnoreNotFound(err) != nil {
				return false, err
			}
			if apierrors.IsNotFound(err) {
				if want {
					return false, nil
				}
				continue
			}
			owner := meta.GetControllerOf(got)
			if !want || owner == nil || owner.UID != first.UID || got.GetLabels()[catalog.OwnerLabel] != catalog.Owner || !reflect.DeepEqual(got.Object["spec"], expected.Object["spec"]) {
				t.Logf("unexpected %s spec %v", got.GetKind(), got.Object["spec"])
				return false, nil
			}
		}
		return true, nil
	}
	poll := func(space string, want bool) {
		t.Helper()
		if err := wait.PollUntilContextTimeout(ctx, 150*time.Millisecond, 40*time.Second, true, func(ctx context.Context) (bool, error) { return check(space, want) }); err != nil {
			t.Fatalf("Wizard grants in %s, expected %t: %v", space, want, err)
		}
	}
	poll(ns.Name, true)
	poll(member.Name, false)
	// A conflict with another policy owner withdraws the browser NP. Restoring
	// ownership lets the controller recover without reinstalling the chart.
	auth := fm.WizardObjects(ns.Name)[2]
	if err := c.Get(ctx, client.ObjectKeyFromObject(&auth), &auth); err != nil {
		t.Fatal(err)
	}
	setOwner := func(owner string) {
		t.Helper()
		labels := auth.GetLabels()
		labels[catalog.OwnerLabel] = owner
		auth.SetLabels(labels)
		if err := c.Update(ctx, &auth); err != nil {
			t.Fatal(err)
		}
	}
	setOwner("another-writer")
	first.Annotations["test.olares.io/reconcile"] = "conflict"
	if err := c.Update(ctx, first); err != nil {
		t.Fatal(err)
	}
	key := client.ObjectKey{Namespace: ns.Name, Name: catalog.Prefix + catalog.WizardPolicy}
	if err := wait.PollUntilContextTimeout(ctx, 150*time.Millisecond, 40*time.Second, true, func(ctx context.Context) (bool, error) {
		err := c.Get(ctx, key, &netv1.NetworkPolicy{})
		return apierrors.IsNotFound(err), client.IgnoreNotFound(err)
	}); err != nil {
		t.Fatal(err)
	}
	setOwner(catalog.Owner)
	poll(ns.Name, true)
	route := fm.WizardObjects(ns.Name)[1]
	if err := c.Get(ctx, client.ObjectKeyFromObject(&route), &route); err != nil {
		t.Fatal(err)
	}
	rules, _, err := unstructured.NestedSlice(route.Object, "spec", "rules")
	if err != nil || len(rules) != 1 {
		t.Fatalf("read Wizard route rules: %v", err)
	}
	rules[0] = map[string]any{"matches": []any{map[string]any{"path": map[string]any{"type": "Exact", "value": "/activation"}}}}
	if err := unstructured.SetNestedSlice(route.Object, rules, "spec", "rules"); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, &route); err != nil {
		t.Fatal(err)
	}
	first.Annotations["test.olares.io/reconcile"] = "drift"
	if err := c.Update(ctx, first); err != nil {
		t.Fatal(err)
	}
	poll(ns.Name, true)
	previousUID := first.UID
	if err := c.Delete(ctx, first); err != nil {
		t.Fatal(err)
	}
	first = wizard(ns.Name, "wizard")
	first.Spec.Type = core.ServiceTypeNodePort
	first.Spec.Ports[0].NodePort = 30180
	if err := c.Create(ctx, first); err != nil || first.UID == previousUID {
		t.Fatalf("recreate Wizard Service: %v", err)
	}
	poll(ns.Name, true)
	first.Spec.Type = core.ServiceTypeClusterIP
	first.Spec.Ports[0].NodePort = 0
	if err := c.Update(ctx, first); err != nil {
		t.Fatal(err)
	}
	poll(ns.Name, false)
}
