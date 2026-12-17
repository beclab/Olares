package projection

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func installed(t *testing.T) (Installation, access.Registry) {
	t.Helper()
	h := meshFixture(t, "target")
	target := access.Receiver{Instance: access.Instance{Namespace: h.Name, NamespaceUID: h.UID, Account: "api", AccountUID: "api-sa", WorkloadUID: h.Listeners[0].Workload, Application: "app-service", InstallationUID: "app", Owner: "platform"}, Service: "api", ServiceUID: "svc", PortName: "api", Port: 6755, TargetPort: 6755, Selector: h.Listeners[0].Selector}
	set, policy := new(unstructured.Unstructured), new(unstructured.Unstructured)
	require.NoError(t, set.UnmarshalJSON([]byte(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppCapabilitySet","metadata":{"name":"api","namespace":"os-app-access","uid":"set"},"spec":{"target":{"namespace":"os-framework","service":"api","portName":"api","serviceAccount":"api"},"capabilities":[{"name":"read","method":"GET","path":"/app-service/v1/systemenvs"}]}}`)))
	require.NoError(t, policy.UnmarshalJSON([]byte(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppAccessPolicy","metadata":{"name":"read","namespace":"os-app-access","uid":"policy"},"spec":{"system":{"targetRef":"api","capabilities":["read"],"source":{"namespaceType":"UserSpace","application":"desktop","serviceAccount":"system-frontend"}},"desiredState":"Active"}}`)))
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), set.DeepCopy(), policy.DeepCopy())
	g := Registration{Set: set, Policy: policy, Target: target}
	i := Installation{Mesh: []MeshHandoff{h}, Evidence: access.Evidence{}, EvidenceUntil: time.Now().Add(time.Hour)}

	var objects []runtime.Object
	pods := map[string]core.Pod{}
	for _, grant := range h.Catalog {
		uid := types.UID(grant.Namespace)
		c := Caller{Instance: access.Instance{Application: "desktop", Account: grant.Account, Namespace: grant.Namespace, NamespaceType: "UserSpace", NamespaceUID: uid, AccountUID: "sa-" + uid, Owner: strings.TrimPrefix(grant.Namespace, "user-space-"), InstallationUID: "install-" + uid, WorkloadUID: "sts-" + uid}, Selector: map[string]string{"app": "desktop"}}

		g.Callers = append(g.Callers, c)
	}

	owner := func(kind string, uid types.UID) []metav1.OwnerReference {
		return []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: kind, Name: "work", UID: uid, Controller: ptr.To(true)}}
	}
	for _, c := range append(g.Callers, Caller{Instance: target.Instance, Selector: target.Selector}) {
		s := c.Instance
		ns := s.Namespace
		base, err := Baseline(ns)
		require.NoError(t, err)
		i.Network = append(i.Network, Handoff{Name: ns, UID: s.NamespaceUID, Release: h.Release, Exclusive: true, Digest: Digest([]net.NetworkPolicy{meshIngress(ns), base})})
		objects = append(objects, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, UID: s.NamespaceUID}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}, &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: s.Account, Namespace: ns, UID: s.AccountUID}}, &apps.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "work", Namespace: ns, UID: s.WorkloadUID}})
		p := core.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "pod", UID: "pod-" + s.NamespaceUID, OwnerReferences: owner("StatefulSet", s.WorkloadUID), Labels: meshed(c.Selector).MatchLabels}}
		p.Spec.ServiceAccountName = s.Account
		p.Spec.Containers = []core.Container{{Ports: []core.ContainerPort{{ContainerPort: 6755, Protocol: core.ProtocolTCP}}}}
		p.Status.Conditions = []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}
		p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "linkerd-proxy", ContainerID: "current", Ready: true, State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
		p.Status.PodIPs = []core.PodIP{{IP: "10.0.0.1"}}
		i.Evidence[p.UID] = "current"
		pods[ns] = p
	}
	i.Registrations = []Registration{g}
	svc := &core.Service{ObjectMeta: metav1.ObjectMeta{Name: target.Service, UID: target.ServiceUID, Namespace: h.Name}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: target.Selector, Ports: []core.ServicePort{{Name: "api", Port: 6755, TargetPort: intstr.FromInt(6755), Protocol: core.ProtocolTCP}}}}
	k := fake.NewClientset(append(objects, svc)...)
	k.PrependReactor("list", "pods", func(a kt.Action) (bool, runtime.Object, error) {
		return true, &core.PodList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: []core.Pod{pods[a.GetNamespace()]}}, nil
	})
	k.PrependReactor("list", "endpointslices", func(a kt.Action) (bool, runtime.Object, error) {
		slice := discovery.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Namespace: h.Name, Labels: map[string]string{discovery.LabelServiceName: svc.Name}, OwnerReferences: owner("Service", svc.UID)}}
		slice.Ports = []discovery.EndpointPort{{Name: ptr.To("api"), Port: ptr.To(int32(6755)), Protocol: ptr.To(core.ProtocolTCP)}}
		slice.Endpoints = []discovery.Endpoint{{TargetRef: &core.ObjectReference{Kind: "Pod", Namespace: h.Name, Name: "pod", UID: pods[h.Name].UID}, Addresses: []string{"10.0.0.1"}, Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}}}
		return true, &discovery.EndpointSliceList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: []discovery.EndpointSlice{slice}}, nil
	})
	return i, access.Registry{Client: k, Dynamic: dc}
}

func TestInstalledGrantInventory(t *testing.T) {
	i, r := installed(t)
	ctx := t.Context()
	check := func(network, grants int, now time.Time) {
		t.Helper()
		out, err := i.desired(ctx, r, now)
		require.NoError(t, err)
		require.Len(t, out.Network, network)
		for _, policy := range out.Network {
			require.Equal(t, []net.PolicyType{net.PolicyTypeIngress}, policy.Spec.PolicyTypes)
			require.Nil(t, policy.Spec.Egress)
		}
		require.Len(t, out.grants, grants)
		if grants == 0 {
			require.Len(t, out.Mesh, 1)
		} else {
			require.Len(t, out.Mesh, 4)
		}
	}
	now := time.Now()
	check(6, 2, now)
	check(6, 0, i.EvidenceUntil)
	delete(i.Evidence, "pod-user-space-alice")
	check(6, 1, now)
	g := i.Registrations[0]
	g.Policy.SetUID("replacement")
	check(6, 0, now)
	g.Policy.SetUID("policy")
	g.Set.SetUID("replacement")
	check(6, 0, now)
	g.Set.SetUID("set")
	dc := r.Dynamic.(*dynamicfake.FakeDynamicClient)
	fail := errors.New("offline")
	dc.PrependReactor("get", "appaccesspolicies", func(kt.Action) (bool, runtime.Object, error) { return true, nil, fail })
	_, err := i.Step(ctx, r, now)
	require.ErrorIs(t, err, fail)
	for _, a := range dc.Actions() {
		require.Equal(t, "get", a.GetVerb())
	}
	for _, mutate := range []func(*Installation){
		func(i *Installation) { i.Network = nil }, func(i *Installation) { i.Network[0].Exclusive = false },
		func(i *Installation) { i.Network[1].Digest = "other" }, func(i *Installation) { i.Mesh = nil },
		func(i *Installation) { i.Mesh[0].UID = "other" }, func(i *Installation) { i.Network[0].UID = "new" },
		func(i *Installation) { i.Registrations[0].Set = nil },
	} {
		i, r := installed(t)
		mutate(&i)
		_, err := i.desired(ctx, r, now)
		require.Error(t, err)
	}
}
