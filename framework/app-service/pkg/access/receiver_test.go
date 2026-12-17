package access

import (
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

func receiverFixture() (Receiver, Endpoints) {
	r := Receiver{Instance: Instance{Namespace: "os-framework", Application: "app-service", Account: "app-service-runtime", Owner: "platform", NamespaceUID: "ns", InstallationUID: "installed", WorkloadUID: "sts", AccountUID: "sa"}, Service: "app-service", ServiceUID: "svc", PortName: "api", Port: 6755, TargetPort: 6755, Selector: map[string]string{"tier": "app-service"}}
	var l Endpoints
	l.Namespace.Name, l.Namespace.UID = r.Namespace, r.NamespaceUID
	l.Account.Name, l.Account.UID, l.Account.Namespace = r.Account, r.AccountUID, r.Namespace
	l.Service.Name, l.Service.UID, l.Service.Namespace = r.Service, r.ServiceUID, r.Namespace
	l.Service.Spec = core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"tier": "app-service"}, Ports: []core.ServicePort{{Name: "api", Protocol: core.ProtocolTCP, Port: 6755, TargetPort: intstr.FromInt(6755)}}}
	owner := func(uid types.UID) []metav1.OwnerReference {
		return []metav1.OwnerReference{{UID: uid, Controller: ptr.To(true)}}
	}
	var pod core.Pod
	pod.Namespace, pod.Name, pod.UID = r.Namespace, "app-service-0", "pod"
	pod.OwnerReferences = owner(r.WorkloadUID)
	pod.Labels = map[string]string{"tier": "app-service", "linkerd.io/control-plane-ns": "os-mesh"}
	pod.Spec.ServiceAccountName = r.Account
	pod.Spec.Containers = []core.Container{{Ports: []core.ContainerPort{{Name: "api", ContainerPort: 6755, Protocol: core.ProtocolTCP}}}}
	pod.Status.Conditions = []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}
	pod.Status.PodIPs = []core.PodIP{{IP: "10.0.0.1"}}
	l.Pods = []core.Pod{pod}
	l.MeshPods = map[types.UID]bool{"pod": true}
	var s discovery.EndpointSlice
	s.Namespace = r.Namespace
	s.OwnerReferences = owner(r.ServiceUID)
	s.Labels = map[string]string{discovery.LabelServiceName: r.Service}
	s.Ports = []discovery.EndpointPort{{Name: ptr.To("api"), Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(int32(6755))}}
	s.Endpoints = []discovery.Endpoint{{Addresses: []string{"10.0.0.1"}, TargetRef: &core.ObjectReference{Namespace: r.Namespace, Name: pod.Name, Kind: "Pod", UID: pod.UID}, Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}}}
	l.Slices = []discovery.EndpointSlice{s}
	return r, l
}

func TestReceiver(t *testing.T) {
	set := desktopRelease(t).Set
	r, l := receiverFixture()
	require.NoError(t, r.Validate(set, l))
	l.Service.Spec.Ports[0].TargetPort = intstr.FromString("api")
	require.NoError(t, r.Validate(set, l))
	for _, change := range []func(*Endpoints){
		func(l *Endpoints) { l.Account.UID = "replaced" },
		func(l *Endpoints) { l.Service.UID = "replaced" },
		func(l *Endpoints) { l.Service.Spec.Ports[0].TargetPort = intstr.FromInt(8444) },
		func(l *Endpoints) { l.Pods[0].Spec.ServiceAccountName = "os-internal" },
		func(l *Endpoints) { l.Pods[0].OwnerReferences = nil },
		func(l *Endpoints) { l.Pods[0].Status.Conditions = nil },
		func(l *Endpoints) { l.MeshPods = nil },
		func(l *Endpoints) { l.Slices = nil },
		func(l *Endpoints) { l.Slices[0].Ports = nil },
		func(l *Endpoints) { l.Slices[0].Ports[0].Port = ptr.To(int32(8444)) },
		func(l *Endpoints) { l.Slices[0].OwnerReferences = nil },
		func(l *Endpoints) { l.Slices[0].Endpoints[0].Conditions.Ready = nil },
		func(l *Endpoints) {
			l.Slices[0].Endpoints[0].Addresses = append(l.Slices[0].Endpoints[0].Addresses, "10.0.0.2")
		},
		func(l *Endpoints) {
			ep := l.Slices[0].Endpoints[0].DeepCopy()
			ep.TargetRef.UID = "intruder"
			l.Slices[0].Endpoints = append(l.Slices[0].Endpoints, *ep)
		},
	} {
		r, l := receiverFixture()
		change(&l)
		require.Error(t, r.Validate(set, l))
	}
}
