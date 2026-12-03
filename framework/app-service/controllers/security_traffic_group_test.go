package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

func TestReconcileNamespaceTrafficGroupLabels(t *testing.T) {
	tests := []struct {
		namespace string
		from      string
		want      string
	}{
		{namespace: "os-network", from: security.TrafficGroupApp, want: security.TrafficGroupL4},
		{namespace: "os-gateway", want: security.TrafficGroupGateway},
		{namespace: "os-mesh", want: security.TrafficGroupMesh},
		{namespace: "os-app-access", from: security.TrafficGroupOSFramework, want: security.TrafficGroupMesh},
		{namespace: "user-space-alice", from: security.TrafficGroupMesh, want: security.TrafficGroupUserSpace},
	}
	for _, tt := range tests {
		t.Run(tt.namespace, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), loggerKey, logr.Discard())
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
				Name:   tt.namespace,
				Labels: map[string]string{"example.com/keep": "true"},
			}}
			if tt.from != "" {
				ns.Labels[security.TrafficGroupLabel] = tt.from
			}
			c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(ns).Build()
			r := &SecurityReconciler{
				Client: c,
				DynamicClient: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme.Scheme, map[schema.GroupVersionResource]string{
					{Group: "argoproj.io", Version: "v1alpha1", Resource: "cronworkflows"}: "CronWorkflowList",
					{Group: "apps.kubeblocks.io", Version: "v1", Resource: "clusters"}:     "ClusterList",
				}),
			}
			key := client.ObjectKeyFromObject(ns)
			if err := c.Get(ctx, key, ns); err != nil {
				t.Fatal(err)
			}
			if err := r.reconcileNamespaceLabels(ctx, ns); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(ctx, key, ns); err != nil {
				t.Fatal(err)
			}
			if got := ns.Labels[security.TrafficGroupLabel]; got != tt.want {
				t.Fatalf("stored group = %q, want %q", got, tt.want)
			}
			if ns.Labels["example.com/keep"] != "true" {
				t.Fatal("lost unrelated label")
			}
			version := ns.ResourceVersion
			if err := r.reconcileNamespaceLabels(ctx, ns); err != nil {
				t.Fatal(err)
			}
			if err := c.Get(ctx, key, ns); err != nil {
				t.Fatal(err)
			}
			if ns.ResourceVersion != version {
				t.Fatal("reconcile rewrote an already-correct namespace")
			}
		})
	}
}

func TestRestartPreservesMeshAndEgressWithoutRestoringLegacyIngress(t *testing.T) {
	const namespace = "app-alice"
	converged := security.HTTPMeshNetworkPolicy(namespace)
	converged.Annotations = map[string]string{mesh.HTTPMeshNamespaceUIDAnnotation: "namespace-uid"}
	egress := &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "existing-outbound", Namespace: namespace},
		Spec: netv1.NetworkPolicySpec{
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress},
			Egress:      []netv1.NetworkPolicyEgressRule{{To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "203.0.113.0/24"}}}}},
		},
	}
	legacy := &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "app-np", Namespace: namespace},
		Spec: netv1.NetworkPolicySpec{
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress:     []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "192.0.2.0/24"}}}}},
		},
	}
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(&converged, egress, legacy).Build()
	r := &NetworkPolicyReconciler{Client: c}
	if err := r.reconcileExplicitNamespaceIngress(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}); err != nil {
		t.Fatal(err)
	}
	if err := r.pruneLegacyIngress(t.Context(), c, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(legacy), &netv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
		t.Fatalf("legacy policy survived restart: %v", err)
	}
	for _, expected := range []*netv1.NetworkPolicy{&converged, egress} {
		var current netv1.NetworkPolicy
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(expected), &current); err != nil || !reflect.DeepEqual(current.Spec, expected.Spec) {
			t.Fatalf("rollback did not restore or preserve %s: %v", expected.Name, err)
		}
	}
}

func TestAutheliaBFLPolicySurvivesSweepAndRevokesDeletedService(t *testing.T) {
	ctx := context.Background()
	newService := func(namespace, ip string) *corev1.Service {
		return &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "bfl", Namespace: namespace},
			Spec: corev1.ServiceSpec{
				Type: corev1.ServiceTypeClusterIP, ClusterIP: ip, Selector: map[string]string{"tier": "bfl"},
				Ports: []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt(8080), Protocol: corev1.ProtocolTCP}},
			},
		}
	}
	alice := newService("user-space-alice", "10.233.1.11")
	bob := newService("user-space-bob", "10.233.1.12")
	foreign := newService("user-system-alice", "10.233.1.13")
	wrongSelector := newService("user-space-other", "10.233.1.14")
	wrongSelector.Spec.Selector["tier"] = "other"
	r := &NetworkPolicyReconciler{Client: fake.NewClientBuilder().WithScheme(scheme.Scheme).
		WithObjects(alice, bob, foreign, wrongSelector).Build()}
	namespaces := []string{"os-framework", alice.Namespace, bob.Namespace}
	wantRequests := []reconcile.Request{
		{NamespacedName: client.ObjectKey{Name: alice.Namespace}},
		{NamespacedName: client.ObjectKey{Name: "user-system-alice"}},
		{NamespacedName: client.ObjectKey{Name: "os-framework"}},
	}
	if got := trafficGroupNetworkPolicyRequests(ctx, alice); !reflect.DeepEqual(got, wantRequests) {
		t.Fatalf("BFL event enqueues %v, want %v", got, wantRequests)
	}
	reconcileDependencies := func() {
		t.Helper()
		for _, namespace := range namespaces {
			if err := r.reconcileTrafficGroupDependencies(ctx, namespace); err != nil {
				t.Fatal(err)
			}
		}
	}
	getPolicy := func(namespace, direction string) netv1.NetworkPolicy {
		t.Helper()
		var policy netv1.NetworkPolicy
		key := client.ObjectKey{Namespace: namespace, Name: "olares-platform-authelia-bfl-" + direction}
		if err := r.Get(ctx, key, &policy); err != nil {
			t.Fatal(err)
		}
		return policy
	}
	reconcileDependencies()
	out := getPolicy("os-framework", "egress")
	aliceIn := getPolicy(alice.Namespace, "ingress")
	bobIn := getPolicy(bob.Namespace, "ingress")
	if len(out.Spec.Egress) != 4 || len(aliceIn.Spec.Ingress) != 1 || len(bobIn.Spec.Ingress) != 1 {
		t.Fatalf("unexpected BFL grants: egress=%v alice=%v bob=%v", out.Spec, aliceIn.Spec, bobIn.Spec)
	}
	autheliaSelector := map[string]string{"app": "authelia-backend", "traffic.olares.io/platform-mesh": "true"}
	if !reflect.DeepEqual(out.Spec.PodSelector.MatchLabels, autheliaSelector) {
		t.Fatalf("unexpected BFL caller: %v", out.Spec.PodSelector)
	}
	for i, in := range []netv1.NetworkPolicy{aliceIn, bobIn} {
		rule := in.Spec.Ingress[0]
		to := out.Spec.Egress[2*i]
		if len(rule.From) != 1 || len(rule.Ports) != 1 || rule.Ports[0].Port.IntValue() != 8080 ||
			!reflect.DeepEqual(rule.From[0].NamespaceSelector.MatchLabels, map[string]string{"kubernetes.io/metadata.name": "os-framework"}) ||
			!reflect.DeepEqual(rule.From[0].PodSelector.MatchLabels, autheliaSelector) ||
			len(to.To) != 1 || len(to.Ports) != 1 || to.Ports[0].Port.IntValue() != 8080 ||
			to.To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != in.Namespace ||
			!reflect.DeepEqual(to.To[0].PodSelector.MatchLabels, map[string]string{"tier": "bfl"}) {
			t.Fatalf("unexpected BFL peer in %s: ingress=%v egress=%v", in.Namespace, rule, to)
		}
	}
	for _, policy := range []netv1.NetworkPolicy{out, aliceIn, bobIn} {
		if err := r.pruneLegacyIngress(ctx, r.Client, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: policy.Namespace}}, false); err != nil {
			t.Fatal(err)
		}
		var current netv1.NetworkPolicy
		if err := r.Get(ctx, client.ObjectKeyFromObject(&policy), &current); err != nil || current.ResourceVersion != policy.ResourceVersion {
			t.Fatalf("legacy sweep changed policy %s/%s: %v", policy.Namespace, policy.Name, err)
		}
	}
	if err := r.Delete(ctx, alice); err != nil {
		t.Fatal(err)
	}
	reconcileDependencies()
	if got := getPolicy("os-framework", "egress"); !reflect.DeepEqual(got.Spec.Egress, out.Spec.Egress[2:]) {
		t.Fatalf("unexpected egress after deleting Alice's BFL: %v", got.Spec.Egress)
	}
	if got := getPolicy(alice.Namespace, "ingress"); len(got.Spec.Ingress) != 0 {
		t.Fatalf("Alice still has an ingress grant: %v", got.Spec.Ingress)
	}
	if got := getPolicy(bob.Namespace, "ingress"); got.ResourceVersion != bobIn.ResourceVersion {
		t.Fatalf("Bob's policy changed after deleting Alice's BFL: %v", got.Spec)
	}
}

func TestTenantFSNotifyKvrocksReconcilesExactCallers(t *testing.T) {
	ctx := t.Context()
	kvrocks := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: security.KvrocksBackendService.Name, Namespace: security.KvrocksBackendService.Namespace},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.233.1.11",
			Selector: map[string]string{"app": "kvrocks", "app.kubernetes.io/name": "kvrocks"},
			Ports:    []corev1.ServicePort{{Port: 6379, TargetPort: intstr.FromInt(6666), Protocol: corev1.ProtocolTCP}},
		},
	}
	newFSNotify := func(namespace string, port int) *corev1.Service {
		return &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "fsnotify-svc", Namespace: namespace},
			Spec: corev1.ServiceSpec{
				Type: corev1.ServiceTypeClusterIP, Selector: map[string]string{"app": "jfsnotify-proxy"},
				Ports: []corev1.ServicePort{{Port: 5079, TargetPort: intstr.FromInt(port), Protocol: corev1.ProtocolTCP}},
			},
		}
	}
	alice := newFSNotify("user-system-alice", 5079)
	bob := newFSNotify("user-system-bob", 5080)
	foreign := newFSNotify("user-space-alice", 5079)
	r := &NetworkPolicyReconciler{Client: fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(kvrocks, alice, bob, foreign).Build()}
	requests := trafficGroupNetworkPolicyRequests(ctx, alice)
	if len(requests) != 1 || requests[0].Name != kvrocks.Namespace || len(trafficGroupNetworkPolicyRequests(ctx, foreign)) != 0 {
		t.Fatalf("tenant FSNotify Service change must enqueue Kvrocks ingress: %v", requests)
	}
	readIngress := func() netv1.NetworkPolicy {
		t.Helper()
		if err := r.reconcilePlatformDependencies(ctx, kvrocks.Namespace, true, true); err != nil {
			t.Fatal(err)
		}
		var policy netv1.NetworkPolicy
		if err := r.Get(ctx, client.ObjectKey{Namespace: kvrocks.Namespace, Name: "olares-platform-tenant-fsnotify-kvrocks-ingress"}, &policy); err != nil {
			t.Fatal(err)
		}
		return policy
	}
	ingress := readIngress()
	if !security.IsTrafficGroupManagedNP(&ingress) || !reflect.DeepEqual(ingress.Spec.PodSelector.MatchLabels, kvrocks.Spec.Selector) || len(ingress.Spec.Ingress) != 1 {
		t.Fatalf("unexpected tenant FSNotify ingress: %+v", ingress.Spec)
	}
	rule := ingress.Spec.Ingress[0]
	if len(rule.Ports) != 1 || rule.Ports[0].Port.IntValue() != 6666 || *rule.Ports[0].Protocol != corev1.ProtocolTCP || len(rule.From) != 1 ||
		!reflect.DeepEqual(rule.From[0].NamespaceSelector.MatchLabels, map[string]string{
			"kubernetes.io/metadata.name": alice.Namespace, security.NamespaceTypeLabel: security.Internal, security.NamespaceOwnerLabel: "alice",
		}) || !reflect.DeepEqual(rule.From[0].PodSelector.MatchLabels, alice.Spec.Selector) {
		t.Fatalf("unexpected tenant FSNotify caller or port: %+v", rule)
	}
	if err := r.reconcileTrafficGroupDependencies(ctx, alice.Namespace); err != nil {
		t.Fatal(err)
	}
	var egress netv1.NetworkPolicy
	if err := r.Get(ctx, client.ObjectKey{Namespace: alice.Namespace, Name: "olares-platform-tenant-fsnotify-kvrocks-egress"}, &egress); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(egress.Spec.PodSelector.MatchLabels, alice.Spec.Selector) || len(egress.Spec.Egress) != 2 ||
		egress.Spec.Egress[0].Ports[0].Port.IntValue() != 6666 || egress.Spec.Egress[1].Ports[0].Port.IntValue() != 6379 {
		t.Fatalf("unexpected tenant FSNotify egress: %+v", egress.Spec)
	}
	if err := r.Delete(ctx, alice); err != nil {
		t.Fatal(err)
	}
	if policy := readIngress(); len(policy.Spec.Ingress) != 0 {
		t.Fatalf("deleted FSNotify Service left its Kvrocks grant: %v", policy.Spec.Ingress)
	}
}

func TestTrafficGroupCleanupPreservesManagedPolicies(t *testing.T) {
	ctx := context.WithValue(context.Background(), loggerKey, logr.Discard())
	for _, ns := range []string{"kube-system", "os-framework", "user-system-alice", "user-space-alice"} {
		t.Run(ns, func(t *testing.T) {
			namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}
			baseline := security.NPGroupDefaultDeny(ns)

			obsolete := baseline.DeepCopy()
			obsolete.Name = "olares-traffic-group-same"
			obsolete.Spec = netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}, Ingress: []netv1.NetworkPolicyIngressRule{{}}}
			r := &NetworkPolicyReconciler{Client: fake.NewClientBuilder().WithScheme(scheme.Scheme).
				WithObjects(namespace, &baseline, obsolete).Build()}

			reconcile := func() {
				t.Helper()
				if err := r.pruneLegacyIngress(ctx, r.Client, namespace, false); err != nil {
					t.Fatal(err)
				}
				if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, false); err != nil {
					t.Fatal(err)
				}
			}
			reconcile()
			var policies netv1.NetworkPolicyList
			if err := r.List(ctx, &policies, client.InNamespace(ns)); err != nil {
				t.Fatal(err)
			}
			versions := make(map[string]string)
			for _, policy := range policies.Items {
				versions[policy.Name] = policy.ResourceVersion
			}
			expected := security.BuildTrafficGroupIsolationBundle(ns)
			expected = append(expected, security.BuildTrafficGroupDependencyPolicies(ns, nil, nil)...)
			expected = append(expected, security.BuildPlatformTrafficPolicies(ns, nil)...)
			for _, policy := range expected {
				if broadTrafficGroupIngress(policy.Name) {
					if _, ok := versions[policy.Name]; ok {
						t.Fatalf("broad grant %s was recreated", policy.Name)
					}
					continue
				}
				if _, ok := versions[policy.Name]; !ok {
					t.Fatalf("missing policy %s", policy.Name)
				}
			}
			reconcile()
			for name, version := range versions {
				var policy netv1.NetworkPolicy
				if err := r.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &policy); err != nil {
					t.Fatal(err)
				}
				if policy.ResourceVersion != version {
					t.Fatalf("unchanged policy %s rewritten or recreated", name)
				}
			}
			if err := r.Get(ctx, client.ObjectKeyFromObject(obsolete), &netv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
				t.Fatalf("obsolete policy not pruned: %v", err)
			}
		})
	}
}

func TestTrafficGroupAPIDestinationsRotateWhileMeshIsUnready(t *testing.T) {
	ctx := context.WithValue(context.Background(), loggerKey, logr.Discard())
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-framework"}}
	baseline := security.NPGroupDefaultDeny(namespace.Name)
	meta := metav1.ObjectMeta{Namespace: "default", Name: "kubernetes"}
	service := &corev1.Service{ObjectMeta: meta, Spec: corev1.ServiceSpec{
		Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.233.0.1",
		Ports: []corev1.ServicePort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 443}},
	}}
	endpoints := &corev1.Endpoints{ObjectMeta: meta, Subsets: []corev1.EndpointSubset{{
		Addresses: []corev1.EndpointAddress{{IP: "192.168.128.102"}},
		Ports:     []corev1.EndpointPort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 6443}},
	}}}
	readError := errors.New("API source unavailable")
	var failSource client.Object
	r := &NetworkPolicyReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme.Scheme).
			WithObjects(namespace, service, endpoints).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if key == kubernetesAPIKey && reflect.TypeOf(obj) == reflect.TypeOf(failSource) {
						return readError
					}
					return c.Get(ctx, key, obj, opts...)
				},
			}).Build(),
		KubeClient: kubefake.NewSimpleClientset(),
	}
	key := client.ObjectKey{Namespace: namespace.Name, Name: "olares-traffic-group-kube-api-egress"}
	if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, false); !errors.Is(err, errTrafficGroupPending) {
		t.Fatal(err)
	}
	if err := r.Get(ctx, key, &netv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
		t.Fatalf("new isolation policy created while mesh is unready: %v", err)
	}
	foreign := baseline.DeepCopy()
	foreign.Labels = nil
	if err := r.Create(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, false); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, key, &netv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
		t.Fatalf("unowned baseline activated dependency policies: %v", err)
	}
	if err := r.Delete(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	if err := r.Create(ctx, &baseline); err != nil {
		t.Fatal(err)
	}
	check := func(want ...string) {
		t.Helper()
		if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, false); err != nil {
			t.Fatal(err)
		}
		var policy netv1.NetworkPolicy
		if err := r.Get(ctx, key, &policy); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, rule := range policy.Spec.Egress {
			got = append(got, rule.To[0].IPBlock.CIDR)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("API destinations = %v, want %v", got, want)
		}
	}
	check("10.233.0.1/32", "192.168.128.102/32")
	for _, obj := range []client.Object{service, endpoints} {
		var before, after netv1.NetworkPolicy
		if err := r.Get(ctx, key, &before); err != nil {
			t.Fatal(err)
		}
		failSource = obj
		if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, false); !errors.Is(err, readError) {
			t.Fatalf("failed source read was not returned: %v", err)
		}
		failSource = nil
		if err := r.Get(ctx, key, &after); err != nil || after.ResourceVersion != before.ResourceVersion {
			t.Fatalf("failed source read rewrote the policy: %v", err)
		}
	}
	if err := r.Get(ctx, kubernetesAPIKey, endpoints); err != nil {
		t.Fatal(err)
	}
	endpoints.Subsets[0].Addresses[0].IP = "192.168.128.103"
	if err := r.Update(ctx, endpoints); err != nil {
		t.Fatal(err)
	}
	check("10.233.0.1/32", "192.168.128.103/32")
	if err := r.Delete(ctx, endpoints); err != nil {
		t.Fatal(err)
	}
	check("10.233.0.1/32")
	if err := r.Delete(ctx, service); err != nil {
		t.Fatal(err)
	}
	check()
	for _, obj := range []client.Object{service, endpoints} {
		requests := trafficGroupNetworkPolicyRequests(ctx, obj)
		if len(requests) != 6 || requests[0].Name != "kube-system" || requests[1].Name != "os-framework" ||
			requests[2].Name != "os-gateway" || requests[3].Name != "os-mesh" || requests[4].Name != "os-platform" || requests[5].Name != "os-protected" {
			t.Fatalf("API source event did not enqueue both policy namespaces: %+v", requests)
		}
	}
	nats := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "os-platform", Name: "nats"}}
	if got := trafficGroupNetworkPolicyRequests(ctx, nats); len(got) != 2 ||
		got[0].Name != "os-framework" || got[1].Name != "os-platform" {
		t.Fatalf("NATS change did not enqueue both peers: %+v", got)
	}
	endpoints.Namespace = "user-space-test"
	if got := trafficGroupNetworkPolicyRequests(ctx, endpoints); len(got) != 0 {
		t.Fatalf("unrelated API source enqueued reconciles: %+v", got)
	}
}

func TestTrafficGroupAppliesNoEgressBeforeReadinessAndKeepsExistingIsolation(t *testing.T) {
	ctx := context.WithValue(t.Context(), loggerKey, logr.Discard())
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-framework", UID: "namespace-uid"}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace.Name, Name: "native", UID: "pod-uid"},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	objs := []client.Object{namespace, pod}
	for _, key := range []client.ObjectKey{kubernetesAPIKey, {Namespace: "kube-system", Name: "coredns"}} {
		objs = append(objs, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name, UID: "service"}},
			&discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{
				Namespace: key.Namespace, Name: key.Name, Labels: map[string]string{discoveryv1.LabelServiceName: key.Name},
				OwnerReferences: []metav1.OwnerReference{{Kind: "Service", Name: key.Name, UID: "service", Controller: ptr.To(true)}},
			}, Ports: []discoveryv1.EndpointPort{{Name: ptr.To("https"), Port: ptr.To(int32(443))}},
				Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.1"}, Conditions: discoveryv1.EndpointConditions{Ready: ptr.To(true)}}}})
	}
	objs = append(objs, &corev1.Endpoints{ObjectMeta: metav1.ObjectMeta{
		Namespace: kubernetesAPIKey.Namespace, Name: kubernetesAPIKey.Name, UID: "api-endpoints",
	}, Subsets: []corev1.EndpointSubset{{
		Addresses: []corev1.EndpointAddress{{IP: "10.0.0.1"}},
		Ports:     []corev1.EndpointPort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 443}},
	}}})
	var writes []string
	r := &NetworkPolicyReconciler{KubeClient: kubefake.NewSimpleClientset(),
		Client: fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(objs...).
			WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if _, isNetworkPolicy := obj.(*netv1.NetworkPolicy); isNetworkPolicy {
					writes = append(writes, obj.GetName())
					obj.SetUID(types.UID(obj.GetName() + "-uid"))
				}
				return c.Create(ctx, obj, opts...)
			}}).Build()}
	meshinagent.SetMeshControlPlaneReadyCheck(func(context.Context, kubernetes.Interface) bool { return true })
	t.Cleanup(func() { meshinagent.SetMeshControlPlaneReadyCheck(nil) })

	if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, false); !errors.Is(err, errTrafficGroupPending) || len(writes) != 0 {
		t.Fatalf("control plane readiness alone must not write any egress policies: %v, writes %v", err, writes)
	}
	record := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: mesh.EgressReadinessConfig.Namespace, Name: mesh.EgressReadinessConfig.Name},
		Data: map[string]string{namespace.Name: `{"namespaceUID":"namespace-uid","pods":{"native":"pod-uid"},"nativePods":["native"]}`}}
	if err := r.Create(ctx, record); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, false); err != nil {
		t.Fatal(err)
	}
	baseline := security.NPGroupDefaultDeny(namespace.Name)
	if len(writes) <= 1 || writes[len(writes)-1] != baseline.Name {
		t.Fatalf("the default deny must follow dependency and ingress policies: %v", writes)
	}
	t.Run("legacy cutover and rollback", func(t *testing.T) {
		verifyTrafficGroupLegacyRetirement(t, ctx, r, namespace, record)
	})
	if err := r.Delete(ctx, record); err != nil {
		t.Fatal(err)
	}
	meshinagent.SetMeshControlPlaneReadyCheck(nil)
	if err := r.reconcileTrafficGroupNetworkPolicies(ctx, namespace, false); err != nil {
		t.Fatal(err)
	}
	var live netv1.NetworkPolicy
	if err := r.Get(ctx, client.ObjectKeyFromObject(&baseline), &live); err != nil ||
		!reflect.DeepEqual(live.Spec.PolicyTypes, baseline.Spec.PolicyTypes) {
		t.Fatalf("existing egress isolation was removed during an outage: %v, %v", err, live.Spec.PolicyTypes)
	}
}

func verifyTrafficGroupLegacyRetirement(t *testing.T, ctx context.Context, r *NetworkPolicyReconciler, ns *corev1.Namespace, record *corev1.ConfigMap) {
	t.Helper()
	// Reproduce a stored cutover record from a previous installation.
	var templates []*netv1.NetworkPolicy
	for _, role := range []string{"os-system", "files", "system-provider", "system-middleware", "opentelemetry-collector"} {
		templates = append(templates, &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "olares-namespace-" + role + "-ingress"}, Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}}})
	}
	reconcile := func() error {
		retired, err := mesh.RetireTrafficGroupLegacyPolicies(ctx, r.Client, r.Client, ns, false)
		if err != nil {
			return errors.Join(errTrafficGroupCutover, err)
		}
		for _, np := range templates {
			if !retired.Has(np.Name) {
				if err := r.Create(ctx, np.DeepCopy()); err != nil && !apierrors.IsAlreadyExists(err) {
					return err
				}
			}
		}
		return nil
	}
	if err := reconcile(); err != nil {
		t.Fatal(err)
	}
	get := func(name string) netv1.NetworkPolicy {
		t.Helper()
		var policy netv1.NetworkPolicy
		if err := r.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: name}, &policy); err != nil {
			t.Fatal(err)
		}
		return policy
	}
	legacy := get("olares-namespace-os-system-ingress")
	files := get("olares-namespace-files-ingress")
	native := &netv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: ns.Name, Name: "auth-backend-http-mesh",
			Labels: map[string]string{security.RouteControlManagedByLabel: "Helm", security.RouteControlComponentLabel: "auth-backend-http-mesh"},
		},
	}
	if err := r.Create(ctx, native); err != nil {
		t.Fatal(err)
	}

	type revision struct {
		UID             types.UID `json:"uid"`
		ResourceVersion string    `json:"resourceVersion"`
	}
	original := record.Data[ns.Name]
	readiness := original
	legacyRevisions := map[string]revision{legacy.Name: {legacy.UID, legacy.ResourceVersion}}
	replacements := map[string]revision{}
	for _, expected := range security.BuildTrafficGroupIsolationBundle(ns.Name) {
		replacement := get(expected.Name)
		replacements[replacement.Name] = revision{replacement.UID, replacement.ResourceVersion}
	}
	replacements[native.Name] = revision{native.UID, native.ResourceVersion}
	updateRecord := func() {
		t.Helper()
		var plan map[string]any
		if err := json.Unmarshal([]byte(readiness), &plan); err != nil {
			t.Fatal(err)
		}
		plan["trafficGroupCutover"] = map[string]any{"legacyPolicies": legacyRevisions, "replacementPolicies": replacements}
		data, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		record.Data[ns.Name] = string(data)
		if err := r.Update(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	legacyRevisions[native.Name] = revision{native.UID, native.ResourceVersion}
	updateRecord()
	if err := reconcile(); !errors.Is(err, errTrafficGroupCutover) || get(legacy.Name).UID != legacy.UID {
		t.Fatalf("a chart-owned policy must block the cutover: %v", err)
	}
	delete(legacyRevisions, native.Name)
	baseline := security.NPGroupDefaultDeny(ns.Name)
	baselineRevision := replacements[baseline.Name]
	replacements[baseline.Name] = revision{baselineRevision.UID, "stale"}
	updateRecord()
	if err := reconcile(); !errors.Is(err, errTrafficGroupCutover) || get(legacy.Name).UID != legacy.UID {
		t.Fatalf("stale replacement evidence must preserve legacy ingress: %v", err)
	}
	replacements[baseline.Name] = baselineRevision
	legacyRevisions[legacy.Name] = revision{legacy.UID, "stale"}
	updateRecord()
	if err := reconcile(); !errors.Is(err, errTrafficGroupCutover) || get(legacy.Name).UID != legacy.UID {
		t.Fatalf("a different legacy revision must survive: %v", err)
	}
	legacyRevisions[legacy.Name] = revision{legacy.UID, legacy.ResourceVersion}
	readiness = `{"namespaceUID":"namespace-uid","pods":{"native":"stale-pod-uid"},"nativePods":["native"]}`
	updateRecord()
	if err := reconcile(); !errors.Is(err, errTrafficGroupCutover) || get(legacy.Name).UID != legacy.UID {
		t.Fatalf("outdated workload evidence must preserve legacy ingress: %v", err)
	}
	readiness = original
	updateRecord()
	assertRetirement := func() {
		t.Helper()
		if err := reconcile(); err != nil {
			t.Fatal(err)
		}
		if err := r.Get(ctx, client.ObjectKeyFromObject(&legacy), &netv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
			t.Fatalf("the old writer must stop recreating the retired policy: %v", err)
		}
		if get(native.Name).ResourceVersion != native.ResourceVersion {
			t.Fatal("cutover changed a Helm-owned policy")
		}
	}
	assertRetirement()
	if get(files.Name).ResourceVersion != files.ResourceVersion {
		t.Fatal("partial cutover changed a policy outside the legacy set")
	}
	for _, name := range []string{"files-np", "system-provider-np", "system-middleware-np", "opentelemetry-collector-np"} {
		policy := get(security.NamespaceIngressPolicyName(name))
		legacyRevisions[policy.Name] = revision{policy.UID, policy.ResourceVersion}
	}
	updateRecord()
	for range 2 {
		assertRetirement()
		for name := range legacyRevisions {
			key := client.ObjectKey{Namespace: ns.Name, Name: name}
			if err := r.Get(ctx, key, &netv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
				t.Fatalf("legacy policy %s survived full retirement: %v", name, err)
			}
		}
	}
	record.Data[ns.Name] = original
	if err := r.Update(ctx, record); err != nil {
		t.Fatal(err)
	}
	if err := reconcile(); err != nil {
		t.Fatal(err)
	}
	if got := get(legacy.Name); !reflect.DeepEqual(got.Spec, legacy.Spec) || get(baseline.Name).ResourceVersion != baselineRevision.ResourceVersion {
		t.Fatal("rollback must restore legacy ingress and preserve the replacement")
	}
}

type trafficGroupWatchRecorder struct {
	controller.Controller
	watches int
	err     error
}

func (c *trafficGroupWatchRecorder) Watch(source.Source) error {
	c.watches++
	return c.err
}

func TestTrafficGroupWatchesRegisterBothAPISources(t *testing.T) {
	c := &trafficGroupWatchRecorder{}
	if err := watchTrafficGroupNetworkPolicySources(c, nil); err != nil || c.watches != 3 {
		t.Fatalf("registered %d watches, want 3: %v", c.watches, err)
	}
	c.err = errors.New("watch registration failed")
	if err := watchTrafficGroupNetworkPolicySources(c, nil); !errors.Is(err, c.err) || c.watches != 4 {
		t.Fatalf("watch registration continued after failure: %v", err)
	}
}

func TestAppServiceScopePreservesIsolationAndDedicatedPolicy(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-framework", UID: "framework-uid"}}
	replacement := security.HTTPMeshNetworkPolicy(ns.Name)
	replacement.Name = mesh.AppServiceHTTPPolicyName
	replacement.Annotations = map[string]string{mesh.HTTPMeshNamespaceUIDAnnotation: string(ns.UID)}
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(append(testKubernetesAPI(), ns, &replacement)...).Build()
	r := &NetworkPolicyReconciler{Client: c}
	ctx := context.WithValue(t.Context(), loggerKey, logr.Discard())
	key := client.ObjectKey{Namespace: ns.Name, Name: namespaceDenyIngress}
	for range 4 {
		if err := r.reconcileExplicitNamespaceIngress(ctx, ns); err != nil {
			t.Fatal(err)
		}
		var legacy netv1.NetworkPolicy
		if err := c.Get(ctx, key, &legacy); err != nil {
			t.Fatal(err)
		}
		if len(legacy.Spec.Ingress) != 0 {
			t.Fatal("app-service enrollment changes must not restore namespace ingress")
		}
		if err := c.Get(ctx, client.ObjectKeyFromObject(&replacement), &netv1.NetworkPolicy{}); err != nil {
			t.Fatalf("existing replacement was removed by the namespace sweep: %v", err)
		}
	}
}
