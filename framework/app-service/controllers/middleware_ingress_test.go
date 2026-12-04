package controllers

import (
	"context"
	"errors"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestMiddlewareReplacementAndRetry(t *testing.T) {
	ctx := t.Context()
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-platform"}}
	var previous []client.Object
	for _, p := range security.BuildPlatformTrafficPolicies(ns.Name, nil) {
		if catalog.SupersededMiddlewareIngress(&p) != "" {
			p.UID = types.UID(p.Name)
			previous = append(previous, p.DeepCopy())
		}
	}
	if len(previous) != 13 {
		t.Fatalf("expected 13 old per-caller grants, got %d", len(previous))
	}
	for _, name := range []string{"builtin-citus", "tapr-citus", "builtin-nats", "tapr-nats", "builtin-kvrocks", "tapr-kvrocks", "systemserver-citus", "vault-citus-bootstrap", "argo-citus"} {
		p := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "transport-olares-platform-" + name + "-ingress", Namespace: ns.Name, UID: types.UID(name), Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
		if catalog.SupersededMiddlewareIngress(p) == "" {
			t.Fatal(p.Name)
		}
		previous = append(previous, p)
	}
	hold := true
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(previous...).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if hold && obj.GetName() == "transport-allow-kvrocks-tcp-6666" {
				return errors.New("temporarily unavailable")
			}
			// The fake API does not assign server-side UIDs.
			obj.SetUID(types.UID(obj.GetName()))
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	r := &NetworkPolicyReconciler{Client: c}
	if err := r.reconcileExplicitNamespaceIngress(ctx, ns); err == nil {
		t.Fatal("failed replacement went undetected")
	}
	for _, p := range previous {
		if err := c.Get(ctx, client.ObjectKeyFromObject(p), &netv1.NetworkPolicy{}); err != nil {
			t.Fatal("lost old grant before replacement", p.GetName(), err)
		}
	}
	hold = false
	if err := r.reconcileExplicitNamespaceIngress(ctx, ns); err != nil {
		t.Fatal(err)
	}
	for _, p := range previous {
		if err := c.Get(ctx, client.ObjectKeyFromObject(p), &netv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
			t.Fatalf("old grant %s survived: %v", p.GetName(), err)
		}
	}
	var receivers netv1.NetworkPolicyList
	if err := c.List(ctx, &receivers, client.MatchingLabels{catalog.PolicyClassLabel: "middleware"}); err != nil || len(receivers.Items) != 4 {
		t.Fatal(len(receivers.Items), err)
	}
	if err := r.reconcileExplicitNamespaceIngress(ctx, ns); err != nil {
		t.Fatal(err)
	}
	for _, p := range receivers.Items {
		var live netv1.NetworkPolicy
		if err := c.Get(ctx, client.ObjectKeyFromObject(&p), &live); err != nil || live.ResourceVersion != p.ResourceVersion || !strings.HasPrefix(p.Name, "transport-allow-") {
			t.Fatal(p.Name, err)
		}
		proxy := false
		for _, rule := range live.Spec.Ingress {
			for _, peer := range rule.From {
				if peer.PodSelector == nil || peer.PodSelector.MatchLabels["app"] == "olares-app" {
					t.Fatal("unexpected peer", p.Name)
				}
				if peer.PodSelector.MatchLabels["app"] == "systemserver" {
					proxy = true
					if peer.NamespaceSelector.MatchLabels["bytetrade.io/ns-type"] != "user-internal" || peer.PodSelector.MatchLabels["linkerd.io/control-plane-ns"] != "os-mesh" {
						t.Fatal("unscoped proxy", p.Name)
					}
				}
			}
		}
		if proxy != (p.Name != "transport-allow-citus-tcp-5432") {
			t.Fatal("incorrect proxy scope", p.Name)
		}
	}
	foreign := previous[0].(*netv1.NetworkPolicy).DeepCopy()
	foreign.ResourceVersion = ""
	foreign.Annotations = map[string]string{"meta.helm.sh/release-name": "other"}
	if err := c.Create(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileExplicitNamespaceIngress(ctx, ns); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(foreign), &netv1.NetworkPolicy{}); err != nil {
		t.Fatal("changed a foreign grant", err)
	}
}

func TestSystemNamespaceDenyAndClasses(t *testing.T) {
	ctx := t.Context()
	for _, name := range []string{"default", "kube-system", "kube-public", "kube-node-lease", "os-gpu-test"} {
		t.Run(name, func(t *testing.T) {
			c := fake.NewClientBuilder().WithScheme(scheme.Scheme).Build()
			r := &NetworkPolicyReconciler{Client: c}
			ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name}}
			if err := r.reconcileExplicitNamespaceIngress(ctx, ns); err != nil {
				t.Fatal(err)
			}
			for key, class := range map[string]string{namespaceDenyIngress: "default-deny", "transport-internal-mesh": "namespace-transport", "transport-internal-udp": "namespace-transport"} {
				var p netv1.NetworkPolicy
				if err := c.Get(ctx, client.ObjectKey{Namespace: name, Name: key}, &p); err != nil || p.Labels[catalog.PolicyClassLabel] != class {
					t.Fatal(key, p.Labels, err)
				}
				if key == namespaceDenyIngress && !catalog.IsDeny(&p) {
					t.Fatal(p.Spec)
				}
			}
		})
	}
}

func TestFreshGPUNamespaceHasNoDefaultPolicy(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).Build()
	r := &NetworkPolicyReconciler{Client: c}
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "os-gpu"}}
	if err := r.reconcileExplicitNamespaceIngress(t.Context(), ns); err != nil {
		t.Fatal(err)
	}
	var live netv1.NetworkPolicyList
	if err := c.List(t.Context(), &live, client.InNamespace(ns.Name)); err != nil || len(live.Items) != 0 {
		t.Fatalf("fresh GPU namespace: %v, %v", live.Items, err)
	}
}

func TestMiddlewareRetirementNeedsCurrentReplacement(t *testing.T) {
	ctx := t.Context()
	old := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{
		Namespace: "os-platform", Name: "olares-platform-files-kvrocks-ingress", UID: "previous",
	}}
	current := &netv1.NetworkPolicy{ObjectMeta: meta.ObjectMeta{
		Namespace: old.Namespace, Name: "transport-allow-kvrocks-tcp-6666", UID: "replacement",
		Labels: map[string]string{catalog.OwnerLabel: catalog.Owner},
	}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}}
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(old).Build()
	r := &NetworkPolicyReconciler{Client: c}
	var previous netv1.NetworkPolicy
	if err := c.Get(ctx, client.ObjectKeyFromObject(old), &previous); err != nil {
		t.Fatal(err)
	}
	assertHeld := func() {
		t.Helper()
		if err := r.deleteAfterReplacement(ctx, c, &previous, current); err == nil {
			t.Fatal("unverified replacement accepted")
		}
		if err := c.Get(ctx, client.ObjectKeyFromObject(old), &previous); err != nil {
			t.Fatal("previous policy lost", err)
		}
	}
	assertHeld()
	drift := current.DeepCopy()
	drift.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{}}
	if err := c.Create(ctx, drift); err != nil {
		t.Fatal(err)
	}
	assertHeld()
	drift.Spec = current.Spec
	drift.OwnerReferences = []meta.OwnerReference{{Name: "unrelated"}}
	if err := c.Update(ctx, drift); err != nil {
		t.Fatal(err)
	}
	assertHeld()
	drift.OwnerReferences = nil
	if err := c.Update(ctx, drift); err != nil {
		t.Fatal(err)
	}
	if err := r.deleteAfterReplacement(ctx, c, &previous, current); err != nil {
		t.Fatal(err)
	}
}
