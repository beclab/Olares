package mesh

import (
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	gatewayv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
)

func TestCheckEgressReadiness(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mutate       func(*egressReadiness, *corev1.Pod, *appsv1.Deployment, *gatewayv1alpha1.SharedRouteRegistry, *discoveryv1.EndpointSlice)
		want         string
		convergence  bool
		serverPolicy string
		strict       bool
		private      bool
		staleLegacy  bool
		mixedLegacy  bool
		cutover      bool
		foreignGrant bool
	}{
		{name: "current workload and verified authorization"},
		{name: "existing evidence cannot authorize convergence", convergence: true, want: "dedicated CNI attestation"},
		{name: "shared App can converge with cluster-authenticated", convergence: true, serverPolicy: InboundPolicyClusterAuthenticated},
		{name: "private App can converge before access is granted", convergence: true, private: true, serverPolicy: "deny",
			mutate: func(e *egressReadiness, _ *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
				e.Authorizations = nil
			}},
		{name: "private App cannot use a cluster-wide Server fallback", convergence: true, private: true, serverPolicy: InboundPolicyClusterAuthenticated,
			want: "Server application has an inbound policy incompatible"},
		{name: "missing mesh enrollment cannot converge", convergence: true, serverPolicy: InboundPolicyClusterAuthenticated,
			mutate: func(_ *egressReadiness, p *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
				delete(p.Labels, "linkerd.io/control-plane-ns")
			}, want: "required HTTP mesh"},
		{name: "plain Server cannot override ordinary mesh authentication", convergence: true, serverPolicy: "all-unauthenticated", want: "incompatible"},
		{name: "a system Pod cannot use the ordinary default", convergence: true, strict: true, serverPolicy: "deny",
			mutate: func(_ *egressReadiness, p *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
				p.Annotations[LinkerdDefaultInboundPolicyAnnotation] = InboundPolicyClusterAuthenticated
			}, want: "default-deny"},
		{name: "native exceptions cannot authorize convergence", convergence: true, mutate: func(e *egressReadiness, p *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
			e.HTTPMeshConvergence = true
			e.NativePods = []string{p.Name}
		}, want: "no native workloads"},
		{name: "strict proxies with current evidence can prepare convergence", convergence: true, strict: true, serverPolicy: "deny"},
		{name: "a permissive Server overrides the strict Pod default", convergence: true, strict: true, serverPolicy: InboundPolicyClusterAuthenticated, want: "Server application has an inbound policy incompatible"},
		{name: "controller retires inspected HTTP policy and retains replacement on rollback", convergence: true, serverPolicy: "deny", cutover: true, strict: true},
		{name: "controller preserves foreign policy and refuses cutover", convergence: true, serverPolicy: "deny", cutover: true, strict: true, foreignGrant: true},
		{name: "controller preserves policy changed after attestation", convergence: true, strict: true, serverPolicy: "deny", cutover: true, staleLegacy: true},
		{name: "controller refuses to retire mixed ingress and egress", convergence: true, strict: true, serverPolicy: "deny", cutover: true, mixedLegacy: true},
		{name: "rolled pod invalidates its inspection", mutate: func(_ *egressReadiness, p *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
			p.UID = "replacement"
		}, want: "unverified"},
		{name: "sidecar is not ready", mutate: func(_ *egressReadiness, p *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
			p.Status.InitContainerStatuses[0].Ready = false
		}, want: "enforcing mesh"},
		{name: "mesh interception cannot be exempted", mutate: func(e *egressReadiness, p *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
			e.NativePods = []string{p.Name}
			p.Annotations[LinkerdSkipInboundPortsAnnotation] = "80"
		}, want: "enforcing mesh"},
		{name: "remaining replicas not rolled", mutate: func(_ *egressReadiness, _ *corev1.Pod, d *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
			d.Spec.Replicas = ptr.To(int32(2))
		}, want: "rollout"},
		{name: "authorization evidence missing", mutate: func(e *egressReadiness, _ *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
			e.Authorizations = nil
		}, want: "authorization evidence"},
		{name: "stale route readiness", mutate: func(_ *egressReadiness, _ *corev1.Pod, _ *appsv1.Deployment, r *gatewayv1alpha1.SharedRouteRegistry, _ *discoveryv1.EndpointSlice) {
			r.Status.Conditions[0].ObservedGeneration = 1
		}, want: "reviewed generation"},
		{name: "dependency unavailable", mutate: func(_ *egressReadiness, _ *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, e *discoveryv1.EndpointSlice) {
			e.Endpoints[0].Conditions.Ready = ptr.To(false)
		}, want: "no ready endpoints"},
		{name: "dependency slice belongs to old Service", mutate: func(_ *egressReadiness, _ *corev1.Pod, _ *appsv1.Deployment, _ *gatewayv1alpha1.SharedRouteRegistry, e *discoveryv1.EndpointSlice) {
			e.OwnerReferences[0].UID = "old-service"
		}, want: "no ready endpoints"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-alice", UID: "ns"}}
			if tc.convergence {
				ns.Name = "app-alice"
				ns.Labels = map[string]string{HTTPMeshConvergenceLabel: "required"}
				if !tc.private {
					ns.Labels[constants.AppSharedLabel] = constants.AppSharedTrue
				}
				if tc.strict {
					ns.Labels[HTTPMeshDefaultDenyLabel] = "required"
				}
			}
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "frontend", Namespace: ns.Name, UID: "pod",
				Annotations: map[string]string{LinkerdDefaultInboundPolicyAnnotation: InboundPolicyClusterAuthenticated}},
				Spec: corev1.PodSpec{InitContainers: []corev1.Container{
					{Name: "linkerd-init"},
					{Name: LinkerdProxyContainer, RestartPolicy: ptr.To(corev1.ContainerRestartPolicyAlways),
						Env: []corev1.EnvVar{{Name: LinkerdProxyInboundPolicyEnv, Value: InboundPolicyClusterAuthenticated}}},
				}},
				Status: corev1.PodStatus{
					Conditions:            []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
					InitContainerStatuses: []corev1.ContainerStatus{{Name: LinkerdProxyContainer, Ready: true}},
				},
			}
			dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "frontend", Namespace: ns.Name, Generation: 2},
				Spec:   appsv1.DeploymentSpec{Replicas: ptr.To(int32(1))},
				Status: appsv1.DeploymentStatus{ObservedGeneration: 2, UpdatedReplicas: 1, AvailableReplicas: 1, Replicas: 1}}
			var route gatewayv1alpha1.SharedRouteRegistry
			route.ObjectMeta = metav1.ObjectMeta{Name: "sys-desktop", Namespace: ns.Name, UID: "route", Generation: 2}
			route.Spec.RouteMode = gatewayv1alpha1.RouteModeGateway
			route.Status.ObservedGeneration = 2
			route.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Reconciled", ObservedGeneration: 2}}
			plan := egressReadiness{NamespaceUID: ns.UID, Pods: map[string]types.UID{pod.Name: pod.UID},
				Authorizations: []egressAuthorization{{APIVersion: gatewayv1alpha1.GroupVersion.String(),
					Kind: "SharedRouteRegistry", Namespace: ns.Name, Name: route.Name, UID: route.UID, Generation: route.Generation}},
				Dependencies: []string{"os-platform/cache"}}
			objs := []client.Object{ns, pod, dep, &route}
			legacy := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "app-np", Namespace: ns.Name, UID: "legacy", ResourceVersion: "7"}}
			existingEgress := security.NPGroupDefaultDeny(ns.Name)
			if tc.cutover {
				if tc.mixedLegacy {
					legacy = &existingEgress
					legacy.UID, legacy.ResourceVersion = "legacy", "7"
					legacy.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{}}
				}
				existingEgress.Spec.Egress = append(existingEgress.Spec.Egress, netv1.NetworkPolicyEgressRule{
					To: []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: "203.0.113.0/24"}}},
				})
				if tc.mixedLegacy {
					objs = append(objs, legacy)
				} else {
					objs = append(objs, legacy, &existingEgress)
				}
				if !tc.foreignGrant {
					plan.LegacyHTTPPolicies = map[string]legacyHTTPPolicyRevision{legacy.Name: {UID: legacy.UID, ResourceVersion: legacy.ResourceVersion}}
					if tc.staleLegacy {
						legacy.ResourceVersion = "8"
					}
				}
			}
			if tc.serverPolicy != "" {
				plan.HTTPMeshConvergence = true
				pod.Labels = map[string]string{"linkerd.io/control-plane-ns": LinkerdNamespace}
				pod.Annotations[LinkerdServerTLSModeAnnotation] = MTLSModeRequired
				if tc.strict || tc.private {
					pod.Annotations[LinkerdDefaultInboundPolicyAnnotation] = "deny"
					pod.Spec.InitContainers[1].Env[0].Value = "deny"
				}
				objs = append(objs, &unstructured.Unstructured{Object: map[string]any{
					"apiVersion": "policy.linkerd.io/v1beta3",
					"kind":       "Server",
					"metadata":   map[string]any{"namespace": ns.Name, "name": "application"},
					"spec":       map[string]any{"accessPolicy": tc.serverPolicy},
				}})
			}
			for _, key := range []client.ObjectKey{
				{Namespace: "default", Name: "kubernetes"}, {Namespace: "kube-system", Name: "coredns"},
				{Namespace: "os-mesh", Name: "linkerd-dst"}, {Namespace: "os-mesh", Name: "linkerd-identity"},
				{Namespace: "os-mesh", Name: "linkerd-policy"}, {Namespace: "os-platform", Name: "cache"},
			} {
				uid := types.UID(key.Name)
				service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name, UID: uid}}
				slice := &discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name,
					Labels: map[string]string{discoveryv1.LabelServiceName: key.Name}, OwnerReferences: []metav1.OwnerReference{
						{Kind: "Service", Name: key.Name, UID: uid, Controller: ptr.To(true)},
					}}, Ports: []discoveryv1.EndpointPort{{Port: ptr.To(int32(1234))}},
					Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.1"},
						Conditions: discoveryv1.EndpointConditions{Ready: ptr.To(true)}}}}
				if key.Name == "cache" && tc.mutate != nil {
					tc.mutate(&plan, pod, dep, &route, slice)
				}
				if key.Name == "kubernetes" {
					// A real apiserver slice can be ownerless.
					slice.OwnerReferences = nil
					slice.Ports[0].Name = ptr.To("https")
					objs = append(objs, &corev1.Endpoints{ObjectMeta: service.ObjectMeta, Subsets: []corev1.EndpointSubset{{
						Addresses: []corev1.EndpointAddress{{IP: slice.Endpoints[0].Addresses[0]}},
						Ports:     []corev1.EndpointPort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: *slice.Ports[0].Port}},
					}}})
				}
				objs = append(objs, service, slice)
			}
			record, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			objs = append(objs, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Namespace: EgressReadinessConfig.Namespace, Name: EgressReadinessConfig.Name},
				Data: map[string]string{ns.Name: string(record)}})
			s := runtime.NewScheme()
			for _, register := range []func(*runtime.Scheme) error{scheme.AddToScheme, gatewayv1alpha1.AddToScheme} {
				if err := register(s); err != nil {
					t.Fatal(err)
				}
			}
			if tc.convergence {
				s.AddKnownTypeWithName(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "ServerList"}, &unstructured.UnstructuredList{})
			}
			c := fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
			if tc.cutover {
				verifyHTTPMeshCutover(t, c, ns, legacy, tc.foreignGrant || tc.staleLegacy || tc.mixedLegacy)
				var preserved netv1.NetworkPolicy
				if err := c.Get(t.Context(), client.ObjectKeyFromObject(&existingEgress), &preserved); err != nil ||
					!apiequality.Semantic.DeepEqual(existingEgress.Spec, preserved.Spec) {
					t.Fatalf("existing outbound policy changed: %v", err)
				}
				return
			}
			var got error
			if tc.convergence {
				np, err := PrepareHTTPMeshNetworkPolicy(t.Context(), c, ns)
				got = err
				if err == nil && (np == nil || np.Name != security.HTTPMeshNetworkPolicyName || np.Namespace != ns.Name) {
					t.Fatalf("convergence prepared an unexpected policy: %+v", np)
				}
				if err != nil && np != nil {
					t.Fatal("failed preflight prepared a policy")
				}
			} else {
				got = CheckEgressReadiness(t.Context(), c, ns)
			}
			if tc.want == "" && got != nil || tc.want != "" && (got == nil || !strings.Contains(got.Error(), tc.want)) {
				t.Fatalf("readiness = %v, want %q", got, tc.want)
			}
		})
	}
}

func verifyHTTPMeshCutover(t *testing.T, c client.Client, ns *corev1.Namespace, legacy *netv1.NetworkPolicy, foreign bool) {
	t.Helper()
	ctx := t.Context()
	key := client.ObjectKey{Namespace: ns.Name, Name: security.HTTPMeshNetworkPolicyName}
	handled, err := ReconcileHTTPMeshNetworkPolicy(ctx, c, c, ns)
	if foreign {
		if handled || err == nil || !apierrors.IsNotFound(c.Get(ctx, key, &netv1.NetworkPolicy{})) ||
			c.Get(ctx, client.ObjectKeyFromObject(legacy), &netv1.NetworkPolicy{}) != nil {
			t.Fatalf("foreign policy was not preserved before failed cutover: %v", err)
		}
		return
	}
	if !handled || err != nil {
		t.Fatalf("prepare convergence = %v, %v", handled, err)
	}
	if active, err := HTTPMeshTransportConverged(ctx, c, ns.Name); active || err != nil {
		t.Fatalf("an API object without dataplane evidence must not retire projections: %v, %v", active, err)
	}
	if handled, err := ReconcileHTTPMeshNetworkPolicy(ctx, c, c, ns); !handled || err != nil {
		t.Fatalf("namespace policies must remain in their preparation phase: %v, %v", handled, err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(legacy), &netv1.NetworkPolicy{}); err != nil {
		t.Fatalf("legacy policy was retired before dataplane evidence: %v", err)
	}
	var replacement netv1.NetworkPolicy
	if err := c.Get(ctx, key, &replacement); err != nil {
		t.Fatal(err)
	}
	// The API server normally assigns the UID when it creates a policy.
	replacement.UID = "replacement-uid"
	if err := c.Update(ctx, &replacement); err != nil {
		t.Fatal(err)
	}
	var attestation corev1.ConfigMap
	if err := c.Get(ctx, EgressReadinessConfig, &attestation); err != nil {
		t.Fatal(err)
	}
	var evidence egressReadiness
	if err := json.Unmarshal([]byte(attestation.Data[ns.Name]), &evidence); err != nil {
		t.Fatal(err)
	}
	evidence.ReplacementPolicyUID = replacement.UID
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	attestation.Data[ns.Name] = string(data)
	if err := c.Update(ctx, &attestation); err != nil {
		t.Fatal(err)
	}
	if handled, err := ReconcileHTTPMeshNetworkPolicy(ctx, c, c, ns); !handled || err != nil {
		t.Fatalf("activate convergence = %v, %v", handled, err)
	}
	if active, err := HTTPMeshTransportConverged(ctx, c, ns.Name); !active || err != nil {
		t.Fatalf("expected valid transport replacement: %v, %v", active, err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(legacy), &netv1.NetworkPolicy{}); !apierrors.IsNotFound(err) {
		t.Fatalf("reviewed legacy policy still present: %v", err)
	}
	// Losing just the UID must not silently restore ingress for a policy that
	// has already completed staging, including a policy from an older release.
	oldRecord := attestation.Data[ns.Name]
	evidence.ReplacementPolicyUID = ""
	data, err = json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	attestation.Data[ns.Name] = string(data)
	if err := c.Update(ctx, &attestation); err != nil {
		t.Fatal(err)
	}
	if active, err := HTTPMeshTransportConverged(ctx, c, ns.Name); active || err == nil {
		t.Fatalf("missing evidence on a previously active policy silently restored ingress: %v, %v", active, err)
	}
	if handled, err := ReconcileHTTPMeshNetworkPolicy(ctx, c, c, ns); !handled || err == nil {
		t.Fatalf("invalid evidence resumed legacy namespace reconciliation: %v, %v", handled, err)
	}
	attestation.Data[ns.Name] = oldRecord
	if err := c.Update(ctx, &attestation); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, &replacement); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, &replacement); err != nil {
		t.Fatal(err)
	}
	if active, err := HTTPMeshTransportConverged(ctx, c, ns.Name); active || err == nil {
		t.Fatalf("loss of an attested policy would silently restore legacy projections: %v, %v", active, err)
	}
	replacement.ResourceVersion = ""
	replacement.UID = "new-uid"
	if err := c.Create(ctx, &replacement); err != nil {
		t.Fatal(err)
	}
	if active, err := HTTPMeshTransportConverged(ctx, c, ns.Name); active || err == nil {
		t.Fatalf("recreated policy accepted the previous object's attestation: %v, %v", active, err)
	}
	var config corev1.ConfigMap
	if err := c.Get(ctx, EgressReadinessConfig, &config); err != nil {
		t.Fatal(err)
	}
	delete(config.Data, ns.Name)
	if err := c.Update(ctx, &config); err != nil {
		t.Fatal(err)
	}
	if handled, err := ReconcileHTTPMeshNetworkPolicy(ctx, c, c, ns); !handled || err == nil {
		t.Fatalf("missing evidence after cutover must block legacy writes: %v, %v", handled, err)
	}
	if active, err := HTTPMeshTransportConverged(ctx, c, ns.Name); active || err == nil {
		t.Fatalf("missing evidence after cutover must block projected writes: %v, %v", active, err)
	}
	if err := c.Get(ctx, key, &netv1.NetworkPolicy{}); err != nil {
		t.Fatalf("missing evidence removed the installed replacement: %v", err)
	}
}

func TestEgressAuthorizationPolicyMustMatchInspectedRevision(t *testing.T) {
	ref := egressAuthorization{APIVersion: "policy.linkerd.io/v1alpha1", Kind: "AuthorizationPolicy",
		Namespace: "apps", Name: "allow-frontend", UID: "approved-policy", Generation: 2}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": ref.APIVersion, "kind": ref.Kind,
		"metadata": map[string]any{"namespace": ref.Namespace, "name": ref.Name,
			"uid": string(ref.UID), "generation": ref.Generation},
	}}
	c := fake.NewClientBuilder().WithObjects(obj).Build()
	if err := checkEgressAuthorization(t.Context(), c, ref); err != nil {
		t.Fatal(err)
	}
	ref.Generation--
	if err := checkEgressAuthorization(t.Context(), c, ref); err == nil {
		t.Fatal("a different policy generation must invalidate the readiness record")
	}
}

func TestEgressAPIDestinationMustMatchPortAndAddress(t *testing.T) {
	ports := []discoveryv1.EndpointPort{{Name: ptr.To("https"), Port: ptr.To(int32(6443))}}
	subsets := []corev1.EndpointSubset{{
		Addresses: []corev1.EndpointAddress{{IP: "192.0.2.1"}},
		Ports:     []corev1.EndpointPort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 6443}},
	}}
	if !matchesAPIDestination(ports, []string{"192.0.2.1"}, subsets) {
		t.Fatal("expected the API destination in both objects to match")
	}
	if matchesAPIDestination(ports, []string{"192.0.2.2"}, subsets) {
		t.Fatal("slice claiming a different address cannot satisfy readiness")
	}
	ports[0].Port = ptr.To(int32(443))
	if matchesAPIDestination(ports, []string{"192.0.2.1"}, subsets) {
		t.Fatal("slice claiming a different HTTPS port cannot satisfy readiness")
	}
}
