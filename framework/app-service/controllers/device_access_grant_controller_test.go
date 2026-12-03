package controllers

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
)

type grantFixture struct {
	scheme      *runtime.Scheme
	pod         *corev1.Pod
	application *appv1alpha1.Application
	node        *corev1.Node
	session     *appv1alpha1.BluetoothSession
	inventory   deviceinventory.Inventory
}

func newGrantFixture(t *testing.T) grantFixture {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	const (
		namespace  = "demo-alice"
		adapterRef = "devices.bytetrade.io/bluetooth-p-1"
		audioRef   = "devices.bytetrade.io/audio-bt-s-1"
	)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "demo-123", Namespace: namespace, UID: types.UID("pod-uid"),
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "demo"}},
		},
		Spec: corev1.PodSpec{NodeName: "node-a"}, Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	application := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-alice-demo", UID: types.UID("application-uid")},
		Spec: appv1alpha1.ApplicationSpec{Name: "demo", Owner: "alice", Namespace: namespace, Attachments: []appv1alpha1.Attachment{{
			Workload: "demo", Type: "device.bluetooth", Ref: adapterRef, Node: "node-a",
			Permissions: []string{appv1alpha1.AttachmentPermissionAudioCapture},
		}}},
	}
	inventory := deviceinventory.Inventory{
		SchemaVersion: 1,
		Bluetooth:     []deviceinventory.Item{{ResourceName: adapterRef, Adapter: "hci0", Online: true, Selectable: true}},
		Audio: []deviceinventory.Item{{ResourceName: audioRef, Transport: "bluetooth", AdapterRef: adapterRef,
			Address: "93:BD:9A:61:CD:DD", Online: true, Selectable: true, Backend: "pipewire"}},
	}
	inventoryJSON, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-a", Annotations: map[string]string{deviceinventory.Annotation: string(inventoryJSON)}}}
	session := &appv1alpha1.BluetoothSession{
		ObjectMeta: metav1.ObjectMeta{Name: "bt-1", Namespace: namespace},
		Spec: appv1alpha1.BluetoothSessionSpec{Owner: "alice", AppName: "demo", Workload: "demo",
			AdapterRef: adapterRef, Adapter: "hci0", Address: "93:BD:9A:61:CD:DD"},
		Status: appv1alpha1.BluetoothSessionStatus{Holder: &appv1alpha1.BluetoothSessionHolderStatus{PodName: pod.Name, PodUID: pod.UID, Node: "node-a"}, HolderEpoch: 1, Capabilities: []appv1alpha1.BluetoothCapabilityStatus{{
			Type: "device.audio", Direction: "capture", Ref: audioRef, State: appv1alpha1.BluetoothCapabilityStateReady,
		}}},
	}

	return grantFixture{scheme: scheme, pod: pod, application: application, node: node, session: session, inventory: inventory}
}

func TestDeviceAccessGrantReconcilerCreatesAndRevokesGrant(t *testing.T) {
	f := newGrantFixture(t)
	scheme, pod, application, node, session, inventory := f.scheme, f.pod, f.application, f.node, f.session, f.inventory
	const namespace = "demo-alice"
	client := deviceAccessClientBuilder(scheme).WithStatusSubresource(&appv1alpha1.DeviceAccessGrant{}).
		WithObjects(pod, application, node, session).Build()
	reconciler := &DeviceAccessGrantReconciler{Client: client, Scheme: scheme}
	request := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: namespace, Name: pod.Name}}
	if _, err := reconciler.Reconcile(context.Background(), request); err != nil {
		t.Fatal(err)
	}

	var grants appv1alpha1.DeviceAccessGrantList
	if err := client.List(context.Background(), &grants); err != nil {
		t.Fatal(err)
	}
	if len(grants.Items) != 1 {
		t.Fatalf("grant count = %d, want 1", len(grants.Items))
	}
	grant := grants.Items[0]
	if grant.Spec.PodUID != pod.UID || len(grant.Spec.Capabilities) != 1 || grant.Spec.Capabilities[0].Direction != appv1alpha1.DeviceAccessDirectionCapture {
		t.Fatalf("unexpected grant: %#v", grant.Spec)
	}
	if grant.Spec.Capabilities[0].SessionRef != session.Name || grant.Spec.Capabilities[0].HolderEpoch != 1 {
		t.Fatalf("grant holder binding = %#v", grant.Spec.Capabilities[0])
	}

	inventory.Bluetooth[0].Online = false
	inventoryJSON, _ := json.Marshal(inventory)
	if err := client.Get(context.Background(), types.NamespacedName{Name: node.Name}, node); err != nil {
		t.Fatal(err)
	}
	node.Annotations[deviceinventory.Annotation] = string(inventoryJSON)
	if err := client.Update(context.Background(), node); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Reconcile(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if err := client.List(context.Background(), &grants); err != nil {
		t.Fatal(err)
	}
	if len(grants.Items) != 0 {
		t.Fatalf("offline adapter left %d grants", len(grants.Items))
	}
}

func TestDeviceAccessGrantReconcilerReplacesSupersededGrantOfPod(t *testing.T) {
	f := newGrantFixture(t)
	stale := &appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Name: "dag-from-old-application", Namespace: f.pod.Namespace, Labels: map[string]string{
			deviceaccess.PodUIDLabel: deviceaccess.SafeLabelValue(string(f.pod.UID)),
		}},
		Spec: appv1alpha1.DeviceAccessGrantSpec{PodName: f.pod.Name, PodUID: f.pod.UID, Node: "node-a"},
	}
	client := deviceAccessClientBuilder(f.scheme).WithStatusSubresource(&appv1alpha1.DeviceAccessGrant{}).
		WithObjects(f.pod, f.application, f.node, f.session, stale).Build()
	reconciler := &DeviceAccessGrantReconciler{Client: client, Scheme: f.scheme}
	request := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: f.pod.Namespace, Name: f.pod.Name}}
	want := DeviceAccessGrantName(f.application, "demo", f.pod.UID)

	// The first pass creates the replacement; the superseded grant must
	// survive until then so the Pod is never left without a grant.
	if _, err := reconciler.Reconcile(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	var grants appv1alpha1.DeviceAccessGrantList
	if err := client.List(context.Background(), &grants); err != nil {
		t.Fatal(err)
	}
	if len(grants.Items) != 2 {
		t.Fatalf("after creating the replacement: %d grants, want both", len(grants.Items))
	}

	if _, err := reconciler.Reconcile(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if err := client.List(context.Background(), &grants); err != nil {
		t.Fatal(err)
	}
	if len(grants.Items) != 1 || grants.Items[0].Name != want {
		names := make([]string, 0, len(grants.Items))
		for _, grant := range grants.Items {
			names = append(names, grant.Name)
		}
		t.Fatalf("grants = %v, want only %s", names, want)
	}
}
