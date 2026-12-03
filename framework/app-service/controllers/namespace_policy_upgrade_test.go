package controllers

import (
	"context"
	"errors"
	"strings"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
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
				objects := append(testKubernetesAPI(), namespace)
				if ns == security.AppGatewayNamespace {
					bootstrap := catalog.GatewayCallerIngress()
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
					for _, name := range []string{"olares-traffic-group-same", "olares-traffic-group-from-mesh", "olares-traffic-group-from-gateway"} {
						policy := security.NPGroupDefaultDeny(ns)
						policy.Name = name
						policy.Spec = netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}, Ingress: []netv1.NetworkPolicyIngressRule{{}}}
						objects = append(objects, &policy)
					}
				}
				block := upgrade
				c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(objects...).WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
					if _, ok := obj.(*netv1.NetworkPolicy); ok {
						obj.SetUID(types.UID("np-" + obj.GetName()))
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
						if ns == security.AppGatewayNamespace && platformBootstrapPolicyMatches(&np, catalog.GatewayCallerIngress()) {
							continue
						}
						if np.Labels[catalog.OwnerLabel] == catalog.Owner && strings.HasPrefix(np.Name, catalog.Prefix) {
							if np.Name == catalog.Prefix+"internal-udp" {
								if len(np.Spec.Ingress) != 1 || len(np.Spec.Ingress[0].Ports) != 1 || *np.Spec.Ingress[0].Ports[0].Protocol != corev1.ProtocolUDP || len(np.Spec.Ingress[0].From) == 0 {
									t.Fatal("unexpected datagram transport")
								}
							}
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

func testKubernetesAPI() []client.Object {
	return []client.Object{
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "kubernetes", Namespace: "default"}, Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.43.0.1", Ports: []corev1.ServicePort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 443}}}},
		&corev1.Endpoints{ObjectMeta: metav1.ObjectMeta{Name: "kubernetes", Namespace: "default"}, Subsets: []corev1.EndpointSubset{{Addresses: []corev1.EndpointAddress{{IP: "192.0.2.1"}}, Ports: []corev1.EndpointPort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 6443}}}}},
	}
}

func TestControllerKeepsLastAPIGrantWhileEndpointsRecover(t *testing.T) {
	ctx := t.Context()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system"}}
	sources := testKubernetesAPI()
	ep := sources[1].(*corev1.Endpoints)
	saved := ep.DeepCopy()
	ep.Subsets = nil
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(append(sources, ns)...).Build()
	r := &NetworkPolicyReconciler{Client: c, ReadinessReader: c}
	check := func(wantErr bool) {
		t.Helper()
		err := r.reconcileExplicitNamespaceIngress(ctx, ns)
		if (err != nil) != wantErr {
			t.Fatalf("reconcile: %v", err)
		}
	}
	key := client.ObjectKey{Namespace: ns.Name, Name: catalog.Prefix + "controller-api"}
	check(true)
	var policy netv1.NetworkPolicy
	if err := c.Get(ctx, key, &policy); !apierrors.IsNotFound(err) {
		t.Fatalf("isolated controller before ready API endpoint: %v", err)
	}
	setEndpoints := func(subsets []corev1.EndpointSubset) {
		t.Helper()
		var e corev1.Endpoints
		if err := c.Get(ctx, client.ObjectKeyFromObject(saved), &e); err != nil {
			t.Fatal(err)
		}
		e.Subsets = subsets
		if err := c.Update(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	setEndpoints(saved.Subsets)
	check(false)
	if err := c.Get(ctx, key, &policy); err != nil {
		t.Fatal(err)
	}
	rv := policy.ResourceVersion
	setEndpoints(nil)
	check(true)
	if err := c.Get(ctx, key, &policy); err != nil || policy.ResourceVersion != rv {
		t.Fatalf("lost last working policy during discovery outage: %v", err)
	}
	saved.Subsets[0].Addresses[0].IP = "192.0.2.2"
	setEndpoints(saved.Subsets)
	check(false)
	if err := c.Get(ctx, key, &policy); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, rule := range policy.Spec.Egress {
		for _, peer := range rule.To {
			seen[peer.IPBlock.CIDR] = true
		}
	}
	if !seen["192.0.2.2/32"] || seen["192.0.2.1/32"] {
		t.Fatalf("API destinations not rotated: %v", seen)
	}
}
