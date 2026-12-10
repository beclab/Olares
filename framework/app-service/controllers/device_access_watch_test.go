package controllers

import (
	"context"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func deviceAccessClientBuilder(scheme *runtime.Scheme) *fake.ClientBuilder {
	builder := fake.NewClientBuilder().WithScheme(scheme)
	if recognizes(scheme, &corev1.Pod{}) {
		builder = builder.WithIndex(&corev1.Pod{}, deviceAccessPodNodeIndex, indexPodNode)
	}
	if recognizes(scheme, &appv1alpha1.Application{}) {
		builder = builder.
			WithIndex(&appv1alpha1.Application{}, deviceAccessApplicationNamespace, indexApplicationNamespace).
			WithIndex(&appv1alpha1.Application{}, deviceAccessApplicationBluetoothOn, indexApplicationBluetoothNodes)
	}
	return builder
}

func recognizes(scheme *runtime.Scheme, object runtime.Object) bool {
	_, _, err := scheme.ObjectKinds(object)
	return err == nil
}

func gatewayPod(name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "demo-alice"},
		Spec:       corev1.PodSpec{NodeName: "node-a", Containers: []corev1.Container{{Name: "app"}, {Name: deviceaccess.GatewayContainerName}}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
}

func TestGatewayPodPredicateFiltersUnrelatedPodsAndNoise(t *testing.T) {
	plain := gatewayPod("plain")
	plain.Spec.Containers = []corev1.Container{{Name: "app"}}
	if gatewayPodPredicate.Create(event.CreateEvent{Object: plain}) {
		t.Fatal("Pod without the BlueZ gateway was reconciled")
	}
	pod := gatewayPod("demo-1")
	if !gatewayPodPredicate.Create(event.CreateEvent{Object: pod}) {
		t.Fatal("gateway Pod creation was filtered")
	}

	noise := pod.DeepCopy()
	noise.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "app", RestartCount: 3}}
	noise.ResourceVersion = "2"
	if gatewayPodPredicate.Update(event.UpdateEvent{ObjectOld: pod, ObjectNew: noise}) {
		t.Fatal("status noise without an eligibility change was reconciled")
	}
	ready := pod.DeepCopy()
	ready.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	if !gatewayPodPredicate.Update(event.UpdateEvent{ObjectOld: pod, ObjectNew: ready}) {
		t.Fatal("readiness change was filtered")
	}
}

func TestNodeInventoryPredicateIgnoresHeartbeats(t *testing.T) {
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-a", Annotations: map[string]string{deviceinventory.Annotation: `{"schemaVersion":1}`}}}
	heartbeat := node.DeepCopy()
	heartbeat.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}
	if nodeInventoryPredicate.Update(event.UpdateEvent{ObjectOld: node, ObjectNew: heartbeat}) {
		t.Fatal("Node heartbeat was reconciled")
	}
	changed := node.DeepCopy()
	changed.Annotations[deviceinventory.Annotation] = `{"schemaVersion":1,"bluetooth":[]}`
	if !nodeInventoryPredicate.Update(event.UpdateEvent{ObjectOld: node, ObjectNew: changed}) {
		t.Fatal("inventory change was filtered")
	}
}

func TestBluetoothApplicationPredicateIgnoresStatusAndUnrelatedApps(t *testing.T) {
	application := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "demo", Generation: 1},
		Spec:       appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{{Type: "device.bluetooth", Node: "node-a"}}},
	}
	statusOnly := application.DeepCopy()
	statusOnly.Status.State = "running"
	if bluetoothApplicationPredicate.Update(event.UpdateEvent{ObjectOld: application, ObjectNew: statusOnly}) {
		t.Fatal("Application status update was reconciled")
	}
	removed := application.DeepCopy()
	removed.Generation = 2
	removed.Spec.Attachments = nil
	if !bluetoothApplicationPredicate.Update(event.UpdateEvent{ObjectOld: application, ObjectNew: removed}) {
		t.Fatal("removing the Bluetooth attachment was filtered")
	}
	unrelated := &appv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "other"}}
	if bluetoothApplicationPredicate.Create(event.CreateEvent{Object: unrelated}) {
		t.Fatal("Application without Bluetooth was reconciled")
	}
}

func TestSessionRequestsForNodeInventoryChange(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	application := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-alice-demo"},
		Spec: appv1alpha1.ApplicationSpec{Name: "demo", Namespace: "demo-alice", Owner: "alice",
			Attachments: []appv1alpha1.Attachment{{Workload: "demo", Type: "device.bluetooth", Ref: "adapter", Node: "node-a"}}},
	}
	other := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "other-bob-other"},
		Spec: appv1alpha1.ApplicationSpec{Name: "other", Namespace: "other-bob", Owner: "bob",
			Attachments: []appv1alpha1.Attachment{{Workload: "other", Type: "device.bluetooth", Ref: "adapter", Node: "node-b"}}},
	}
	session := &appv1alpha1.BluetoothSession{
		ObjectMeta: metav1.ObjectMeta{Name: "bt-1", Namespace: "demo-alice"},
		Spec:       appv1alpha1.BluetoothSessionSpec{Owner: "alice", AppName: "demo", Workload: "demo"},
	}
	unrelated := &appv1alpha1.BluetoothSession{
		ObjectMeta: metav1.ObjectMeta{Name: "bt-2", Namespace: "other-bob"},
		Spec:       appv1alpha1.BluetoothSessionSpec{Owner: "bob", AppName: "other", Workload: "other"},
	}
	r := &BluetoothSessionReconciler{Client: deviceAccessClientBuilder(scheme).WithObjects(application, other, session, unrelated).Build()}
	requests := r.requestsForNode(context.Background(), &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-a"}})
	if len(requests) != 1 || requests[0].Name != "bt-1" || requests[0].Namespace != "demo-alice" {
		t.Fatalf("node-a inventory change enqueued %v, want only demo-alice/bt-1", requests)
	}
}

func TestBluetoothSessionReconcileOnlySchedulesSlowResync(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	session := &appv1alpha1.BluetoothSession{
		ObjectMeta: metav1.ObjectMeta{Name: "bt-1", Namespace: "demo-alice"},
		Spec:       appv1alpha1.BluetoothSessionSpec{Owner: "alice", AppName: "demo", Workload: "demo", AdapterRef: "adapter"},
	}
	r := &BluetoothSessionReconciler{Client: deviceAccessClientBuilder(scheme).WithStatusSubresource(session).WithObjects(session).Build()}
	result, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(session)})
	if err != nil {
		t.Fatal(err)
	}
	maximum := time.Duration(float64(bluetoothSessionResyncInterval) * (1 + bluetoothSessionResyncJitter))
	if result.RequeueAfter < bluetoothSessionResyncInterval || result.RequeueAfter > maximum {
		t.Fatalf("RequeueAfter = %s, want within [%s, %s]", result.RequeueAfter, bluetoothSessionResyncInterval, maximum)
	}
}
