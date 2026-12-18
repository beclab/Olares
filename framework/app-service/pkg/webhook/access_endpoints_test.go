package webhook

import (
	"testing"

	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func builtinObjects(fault string) []client.Object {
	meta := func(ns, name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Namespace: ns, Name: name, UID: types.UID(ns + "-" + name), Generation: 1}
	}
	bfl := &apps.StatefulSet{ObjectMeta: meta("user-space-alice", "bfl")}
	bfl.Annotations = map[string]string{"username": "alice", "meta.helm.sh/release-name": "launcher-alice", "meta.helm.sh/release-namespace": "user-space-alice"}
	bfl.Status = apps.StatefulSetStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
	if fault == "bfl" {
		bfl.Status.ObservedGeneration = 0
	}
	objects := []client.Object{bfl}
	for _, b := range append(builtinServices("alice"), builtin{"user-space-alice", "wizard", "bfl-wizard", "wizard", 80, 80}, builtin{"os-platform", "tapr-middleware", "middleware-operator", "middleware-service", 80, 9080}) {
		ns := b.namespace
		own := func(kind, name string) []metav1.OwnerReference {
			return []metav1.OwnerReference{{Kind: kind, Name: name, UID: meta(ns, name).UID, Controller: ptr.To(true)}}
		}
		d := &apps.Deployment{ObjectMeta: meta(ns, b.deployment)}
		d.Spec.Template.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
		d.Spec.Template.Spec.ServiceAccountName = b.account
		d.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": b.deployment}}
		d.Status = apps.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
		if fault == b.deployment {
			d.Status.ReadyReplicas = 0
		}
		rs := &apps.ReplicaSet{ObjectMeta: meta(ns, b.deployment+"-rs")}
		rs.OwnerReferences = own("Deployment", d.Name)
		pod := &core.Pod{ObjectMeta: meta(ns, b.deployment+"-pod")}
		pod.OwnerReferences = own("ReplicaSet", rs.Name)
		pod.Spec.ServiceAccountName = b.account
		pod.Labels = map[string]string{"app": b.deployment, "linkerd.io/control-plane-ns": "os-mesh"}
		pod.Status = core.PodStatus{Phase: core.PodRunning, PodIPs: []core.PodIP{{IP: "10.0.0.1"}}, Conditions: []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}, InitContainerStatuses: []core.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}}
		svc := &core.Service{ObjectMeta: meta(ns, b.service)}
		svc.Spec = core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": b.deployment}, Ports: []core.ServicePort{{Protocol: core.ProtocolTCP, Port: b.port, TargetPort: intstr.FromInt32(b.target)}}}
		switch b.service {
		case "market-desktop", "files-desktop", "integration-api":
			svc.Spec.Selector["linkerd.io/control-plane-ns"] = "os-mesh"
		}
		if b.service == "integration-api" {
			svc.Spec.Ports[0].TargetPort = intstr.FromString("http")
		}
		slice := &discovery.EndpointSlice{ObjectMeta: meta(ns, b.service+"-slice")}
		slice.OwnerReferences = own("Service", svc.Name)
		slice.Labels = map[string]string{discovery.LabelServiceName: svc.Name}
		slice.Ports = []discovery.EndpointPort{{Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(b.target)}}
		slice.Endpoints = []discovery.Endpoint{{Addresses: []string{"10.0.0.1"}, Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}, TargetRef: &core.ObjectReference{Kind: "Pod", Namespace: ns, Name: pod.Name, UID: pod.UID}}}
		switch fault {
		case "owner":
			rs.OwnerReferences[0].UID = "different"
		case "account":
			pod.Spec.ServiceAccountName = "borrowed"
		case "service":
			svc.Spec.Selector["app"] = "other"
		case "port":
			svc.Spec.Ports[0].Port++
		case "slice":
			slice.OwnerReferences = nil
		case "address":
			slice.Endpoints[0].Addresses[0] = "10.0.0.2"
		case "stale":
			slice.Endpoints[0].TargetRef.UID = "replaced"
		case "tenant":
			slice.Endpoints[0].TargetRef.Namespace = "user-space-bob"
		case "unmeshed":
			pod.Status.InitContainerStatuses = nil
		}
		if b.service == "files-desktop" {
			ds := &apps.DaemonSet{ObjectMeta: d.ObjectMeta}
			ds.Spec.Selector, ds.Spec.Template = d.Spec.Selector, d.Spec.Template
			ds.Status = apps.DaemonSetStatus{ObservedGeneration: 1, DesiredNumberScheduled: 1, UpdatedNumberScheduled: 1, NumberReady: d.Status.ReadyReplicas, NumberAvailable: d.Status.ReadyReplicas}
			pod.OwnerReferences = own("DaemonSet", d.Name)
			objects = append(objects, ds, pod, svc, slice)
		} else {
			objects = append(objects, d, rs, pod, svc, slice)
		}
	}
	return objects
}

func TestBuiltinsRequireRealMeshEndpoints(t *testing.T) {
	fixture := func(fault string) client.Client {
		return fake.NewClientBuilder().WithObjects(builtinObjects(fault)...).Build()
	}
	pending, err := checkBuiltins(t.Context(), fixture(""), "alice", false)
	require.NoError(t, err)
	require.Empty(t, pending)
	for _, fault := range []string{"bfl", "wizard", "authelia-backend", "market-deployment", "olares-app-deployment", "authelia-deployment", "files", "integration-api", "vault-server", "infisical-deployment"} {
		t.Run(fault, func(t *testing.T) {
			pending, err := checkBuiltins(t.Context(), fixture(fault), "alice", false)
			require.NoError(t, err)
			require.NotEmpty(t, pending)
		})
	}
	for _, fault := range []string{"owner", "account", "service", "port", "slice", "address", "stale", "tenant", "unmeshed"} {
		t.Run(fault, func(t *testing.T) {
			pending, err := checkBuiltins(t.Context(), fixture(fault), "alice", false)
			require.Error(t, err)
			require.Contains(t, pending, "user-space-alice/")
		})
	}
}

func TestMiddlewareRequiresCurrentMeshEndpoint(t *testing.T) {
	for _, fault := range []string{"", "tapr-middleware", "owner", "account", "service", "port", "slice", "address", "stale", "unmeshed"} {
		c := fake.NewClientBuilder().WithObjects(builtinObjects(fault)...).Build()
		ready, err := MiddlewareReady(t.Context(), c)
		if fault == "" {
			require.NoError(t, err)
		}
		require.Equal(t, fault == "", ready, fault)
	}
}
