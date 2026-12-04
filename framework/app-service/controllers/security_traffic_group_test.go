package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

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
			if err := r.reconcilePlatformDependencies(ctx, namespace); err != nil {
				t.Fatal(err)
			}
		}
	}
	getPolicy := func(namespace, direction string) netv1.NetworkPolicy {
		t.Helper()
		var policy netv1.NetworkPolicy
		key := client.ObjectKey{Namespace: namespace, Name: "olares-platform-authelia-bfl-mesh-" + direction}
		if err := r.Get(ctx, key, &policy); err != nil {
			t.Fatal(err)
		}
		return policy
	}
	reconcileDependencies()
	aliceIn := getPolicy(alice.Namespace, "ingress")
	bobIn := getPolicy(bob.Namespace, "ingress")
	autheliaSelector := map[string]string{"app": "authelia-backend", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh"}
	for _, in := range []netv1.NetworkPolicy{aliceIn, bobIn} {
		if len(in.Spec.Ingress) != 1 {
			t.Fatal(in.Spec)
		}
		rule := in.Spec.Ingress[0]
		if len(rule.From) != 1 || len(rule.Ports) != 1 || rule.Ports[0].Port.IntValue() != 4143 ||
			!reflect.DeepEqual(rule.From[0].NamespaceSelector.MatchLabels, map[string]string{"kubernetes.io/metadata.name": "os-framework"}) ||
			!reflect.DeepEqual(rule.From[0].PodSelector.MatchLabels, autheliaSelector) {
			t.Fatalf("unexpected BFL peer in %s: ingress=%v", in.Namespace, rule)
		}
	}
	for _, policy := range []netv1.NetworkPolicy{aliceIn, bobIn} {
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
		if err := r.reconcilePlatformDependencies(ctx, kvrocks.Namespace); err != nil {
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
	if err := r.reconcilePlatformDependencies(ctx, alice.Namespace); err != nil {
		t.Fatal(err)
	}
	var egress netv1.NetworkPolicy
	if err := r.Get(ctx, client.ObjectKey{Namespace: alice.Namespace, Name: "olares-platform-tenant-fsnotify-kvrocks-egress"}, &egress); !apierrors.IsNotFound(err) {
		t.Fatalf("unexpected sender policy: %v", err)
	}
	if err := r.Delete(ctx, alice); err != nil {
		t.Fatal(err)
	}
	if policy := readIngress(); len(policy.Spec.Ingress) != 0 {
		t.Fatalf("deleted FSNotify Service left its Kvrocks grant: %v", policy.Spec.Ingress)
	}
}

func TestStoredLegacyRetirement(t *testing.T) {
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
	record := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: mesh.EgressReadinessConfig.Namespace, Name: mesh.EgressReadinessConfig.Name},
		Data: map[string]string{namespace.Name: `{"namespaceUID":"namespace-uid","pods":{"native":"pod-uid"},"nativePods":["native"]}`}}
	if err := r.Create(ctx, record); err != nil {
		t.Fatal(err)
	}
	for _, p := range security.BuildTrafficGroupIsolationBundle(namespace.Name) {
		if err := r.Create(ctx, &p); err != nil {
			t.Fatal(err)
		}
	}
	verifyTrafficGroupLegacyRetirement(t, ctx, r, namespace, record)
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
