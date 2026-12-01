package controllers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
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
				if ns == security.AppGatewayNamespace {
					bootstrap := security.NewAppGatewayMeshNPOsGateway()
					bootstrap.UID = "helm-bootstrap"
					markHelmBootstrapPolicy(bootstrap)
					objects = append(objects, bootstrap)
				}
				if upgrade {
					for _, role := range roles {
						for _, name := range []string{role + "-np", "olares-namespace-" + role + "-ingress"} {
							objects = append(objects, &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Spec: netv1.NetworkPolicySpec{Ingress: []netv1.NetworkPolicyIngressRule{{}}}})
						}
					}
				}
				if upgrade {
					for _, policy := range security.BuildTrafficGroupIsolationBundle(ns) {
						if broadTrafficGroupIngress(policy.Name) {
							objects = append(objects, policy.DeepCopy())
						}
					}
				}
				block := upgrade
				c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(objects...).WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
					if _, ok := obj.(*netv1.NetworkPolicy); ok {
						if strings.HasSuffix(obj.GetName(), "-np") || strings.HasPrefix(obj.GetName(), "olares-namespace-") && obj.GetName() != namespaceDenyIngress {
							t.Fatalf("recreated %s", obj.GetName())
						}
						if block && obj.GetName() == namespaceDenyIngress {
							return errors.New("injected replacement write failure")
						}
					}
					return c.Create(ctx, obj, opts...)
				}}).Build()
				ctx := t.Context()
				dynamic := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme.Scheme, map[schema.GroupVersionResource]string{
					{Group: "argoproj.io", Version: "v1alpha1", Resource: "cronworkflows"}: "CronWorkflowList",
					{Group: "apps.kubeblocks.io", Version: "v1", Resource: "clusters"}:     "ClusterList",
				})
				reconcile := func() error {
					logger := logr.Discard()
					request := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(namespace)}
					classifier := &SecurityReconciler{Client: c, Logger: &logger, DynamicClient: dynamic}
					if _, err := classifier.Reconcile(ctx, request); err != nil {
						return err
					}
					controller := &NetworkPolicyReconciler{Client: c, ReadinessReader: c, Logger: &logger}
					_, err := controller.Reconcile(ctx, request)
					return err
				}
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
					foundBaseline := false
					for _, np := range live.Items {
						if np.Name == namespaceDenyIngress {
							foundBaseline = true
							if len(np.Spec.Ingress) != 0 || len(np.Spec.PodSelector.MatchLabels)+len(np.Spec.PodSelector.MatchExpressions) != 0 {
								t.Fatal("baseline must deny all ingress")
							}
							continue
						}
						if ns == security.AppGatewayNamespace && platformBootstrapPolicyMatches(&np, security.NewAppGatewayMeshNPOsGateway()) {
							continue
						}
						if !security.IsTrafficGroupManagedNP(&np) || broadTrafficGroupIngress(np.Name) || security.NetworkPolicyIsolatesEgress(&np) {
							t.Fatalf("unexpected policy %s", np.Name)
						}
						for _, rule := range np.Spec.Ingress {
							if len(rule.Ports) == 0 || len(rule.From) == 0 {
								t.Fatalf("unrestricted ingress in %s", np.Name)
							}
						}
					}
					if !foundBaseline {
						t.Fatal("missing ingress isolation")
					}
				}
			})
		}
	}
}
