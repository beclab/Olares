package controllers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestNamespacePolicyInstallUpgradeAndRestart(t *testing.T) {
	for ns, roles := range map[string][]string{
		"kube-system": {"underlayer-system"}, "os-gateway": {"others"},
		"os-framework": {"os-system", "files", "system-provider", "system-middleware", "opentelemetry-collector"},
		"os-protected": {"os-protected", "system-provider"}, "os-network": {"os-network"},
		"user-space-alice": {"user-space"}, "user-system-alice": {"user-system"},
	} {
		for _, upgrade := range []bool{false, true} {
			scenario := "install"
			if upgrade {
				scenario = "upgrade"
			}
			t.Run(ns+"/"+scenario, func(t *testing.T) {
				namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}
				if strings.HasPrefix(ns, "user-") {
					namespace.Labels = map[string]string{"bytetrade.io/ns-owner": "alice"}
				}
				objects := []client.Object{namespace}
				if upgrade {
					for _, role := range roles {
						objects = append(objects, &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: role + "-np", Namespace: ns}})
					}
				}
				block := upgrade
				c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(objects...).WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
					if _, ok := obj.(*netv1.NetworkPolicy); ok {
						if strings.HasSuffix(obj.GetName(), "-np") {
							t.Fatalf("recreated %s", obj.GetName())
						}
						if block && obj.GetName() == "olares-namespace-"+roles[len(roles)-1]+"-ingress" {
							return errors.New("injected replacement write failure")
						}
					}
					return c.Create(ctx, obj, opts...)
				}}).Build()
				ctx := context.WithValue(t.Context(), loggerKey, logr.Discard())
				reconcile := func() error { return (&SecurityReconciler{Client: c}).reconcileNetworkPolicy(ctx, namespace, false) }
				if upgrade {
					if err := reconcile(); err == nil {
						t.Fatal("expected interrupted upgrade")
					}
					for _, role := range roles {
						if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: role + "-np"}, &netv1.NetworkPolicy{}); err != nil {
							t.Fatalf("lost legacy policy before replacement: %v", err)
						}
					}
					block = false
				}
				for range 2 {
					if err := reconcile(); err != nil {
						t.Fatal(err)
					}
					var live netv1.NetworkPolicyList
					if err := c.List(ctx, &live, client.InNamespace(ns)); err != nil {
						t.Fatal(err)
					}
					if len(live.Items) != len(roles) {
						t.Fatalf("unexpected policies: %v", live.Items)
					}
					for _, role := range roles {
						if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: "olares-namespace-" + role + "-ingress"}, &netv1.NetworkPolicy{}); err != nil {
							t.Fatal(err)
						}
					}
				}
			})
		}
	}
}
