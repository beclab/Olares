package controllers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
)

func TestBluetoothSessionStatusRequiresGrantPodAndInventoryMatch(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	const (
		namespace  = "homeassistant-alice"
		adapterRef = "devices.bytetrade.io/bluetooth-s-adapter"
		parentRef  = "devices.bytetrade.io/bluetooth-device-s-parent"
		address    = "80:E4:02:15:90:D0"
	)
	application := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "homeassistant-alice-homeassistant"},
		Spec: appv1alpha1.ApplicationSpec{
			Name: "homeassistant", Namespace: namespace, Owner: "alice",
			Attachments: []appv1alpha1.Attachment{{
				Workload: "homeassistant", Type: "device.bluetooth", Ref: adapterRef, Node: "node-a",
				Permissions: []string{appv1alpha1.AttachmentPermissionAudioCapture},
			}},
		},
	}
	podUID := types.UID("pod-uid")
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "homeassistant-0", Namespace: namespace, UID: podUID,
			OwnerReferences: []metav1.OwnerReference{{Kind: "StatefulSet", Name: "homeassistant"}},
		},
		Spec: corev1.PodSpec{NodeName: "node-a"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{
			Type: corev1.PodReady, Status: corev1.ConditionTrue,
		}}},
	}
	grant := &appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Name: "grant-1", Namespace: namespace},
		Spec: appv1alpha1.DeviceAccessGrantSpec{
			Owner: "alice", AppName: "homeassistant", Workload: "homeassistant",
			PodName: pod.Name, PodUID: pod.UID, Node: "node-a",
			Adapters: []appv1alpha1.DeviceAccessAdapterGrant{{Ref: adapterRef, Adapter: "hci0", Permissions: []appv1alpha1.DeviceAccessPermission{appv1alpha1.DeviceAccessPermissionAudioCapture}}},
		},
	}
	inventory := deviceinventory.Inventory{
		SchemaVersion: 1,
		BluetoothDevices: []deviceinventory.Item{{
			ResourceName: parentRef, AdapterRef: adapterRef, Address: address,
			Online: true, Paired: true, Connected: true, ServicesResolved: true,
		}},
		Audio: []deviceinventory.Item{{
			ResourceName: "devices.bytetrade.io/audio-bt-s-source", Transport: "bluetooth", ParentRef: parentRef,
			Online: true, Selectable: true, Directions: []string{"playback", "capture"},
		}},
	}
	rawInventory, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-a", Annotations: map[string]string{deviceinventory.Annotation: string(rawInventory)}}}
	session := &appv1alpha1.BluetoothSession{
		ObjectMeta: metav1.ObjectMeta{Name: "session-1", Namespace: namespace},
		Spec: appv1alpha1.BluetoothSessionSpec{
			Owner: "alice", AppName: "homeassistant", Workload: "homeassistant",
			AdapterRef: adapterRef, Adapter: "hci0", Address: address,
		},
	}
	r := &BluetoothSessionReconciler{Client: deviceAccessClientBuilder(scheme).WithObjects(application, pod, grant, node).Build()}
	status, err := r.desiredBluetoothSessionStatus(t.Context(), session, time.Unix(100, 0))
	if err != nil {
		t.Fatal(err)
	}
	if status.Phase != appv1alpha1.BluetoothSessionPhaseConnected || status.PeripheralRef != parentRef || !status.Paired || !status.Connected || !status.ServicesResolved {
		t.Fatalf("status = %#v", status)
	}
	if len(status.Capabilities) != 1 {
		t.Fatalf("capabilities = %#v", status.Capabilities)
	}
	if status.Holder == nil || status.Holder.PodUID != podUID || status.HolderEpoch != 1 {
		t.Fatalf("holder = %#v epoch=%d", status.Holder, status.HolderEpoch)
	}
	if status.Capabilities[0].Type != "device.audio" || status.Capabilities[0].Direction != "capture" || status.Capabilities[0].State != appv1alpha1.BluetoothCapabilityStateReady {
		t.Fatalf("audio capability = %#v", status.Capabilities[0])
	}
}

func TestBluetoothSessionStatusRevokedWithoutAdapterGrant(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	application := &appv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-alice-demo"},
		Spec:       appv1alpha1.ApplicationSpec{Name: "demo", Namespace: "demo-alice", Owner: "alice"},
	}
	session := &appv1alpha1.BluetoothSession{
		ObjectMeta: metav1.ObjectMeta{Name: "session-1", Namespace: "demo-alice"},
		Spec:       appv1alpha1.BluetoothSessionSpec{Owner: "alice", AppName: "demo", Workload: "demo", AdapterRef: "adapter"},
	}
	r := &BluetoothSessionReconciler{Client: deviceAccessClientBuilder(scheme).WithObjects(application).Build()}
	status, err := r.desiredBluetoothSessionStatus(t.Context(), session, time.Unix(100, 0))
	if err != nil {
		t.Fatal(err)
	}
	if status.Phase != appv1alpha1.BluetoothSessionPhaseRevoked {
		t.Fatalf("status = %#v", status)
	}
}

func TestBluetoothSessionHolderMigratesToOnlyEligibleReplacementPod(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	const namespace = "demo-alice"
	attachment := &appv1alpha1.Attachment{Workload: "demo", Type: "device.bluetooth", Ref: "adapter-a", Node: "node-a"}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Name: "demo", Owner: "alice", Namespace: namespace}}
	newPod := readyBluetoothHolderPod(namespace, "demo-new", "new-pod", "node-a")
	newGrant := bluetoothHolderGrant(namespace, "grant-new", newPod, "adapter-a")
	session := &appv1alpha1.BluetoothSession{
		ObjectMeta: metav1.ObjectMeta{Name: "bt-session", Namespace: namespace},
		Spec:       appv1alpha1.BluetoothSessionSpec{Owner: "alice", AppName: "demo", Workload: "demo", AdapterRef: "adapter-a"},
		Status: appv1alpha1.BluetoothSessionStatus{
			Holder:      &appv1alpha1.BluetoothSessionHolderStatus{PodName: "demo-old", PodUID: types.UID("old-pod"), Node: "node-a", GrantRef: "grant-old"},
			HolderEpoch: 4,
		},
	}
	r := &BluetoothSessionReconciler{Client: deviceAccessClientBuilder(scheme).WithObjects(newPod, newGrant).Build()}
	holder, epoch, message, err := r.desiredBluetoothSessionHolder(t.Context(), session, application, attachment, time.Unix(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if holder == nil || holder.PodUID != newPod.UID || holder.GrantRef != newGrant.Name || epoch != 5 || message != "" {
		t.Fatalf("holder=%#v epoch=%d message=%q", holder, epoch, message)
	}
}

func TestBluetoothSessionHolderWaitsForExplicitChoiceWithMultiplePods(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	const namespace = "demo-alice"
	attachment := &appv1alpha1.Attachment{Workload: "demo", Type: "device.bluetooth", Ref: "adapter-a", Node: "node-a"}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Name: "demo", Owner: "alice", Namespace: namespace}}
	podA := readyBluetoothHolderPod(namespace, "demo-a", "pod-a", "node-a")
	podB := readyBluetoothHolderPod(namespace, "demo-b", "pod-b", "node-a")
	grantA := bluetoothHolderGrant(namespace, "grant-a", podA, "adapter-a")
	grantB := bluetoothHolderGrant(namespace, "grant-b", podB, "adapter-a")
	session := &appv1alpha1.BluetoothSession{
		ObjectMeta: metav1.ObjectMeta{Name: "bt-session", Namespace: namespace},
		Spec:       appv1alpha1.BluetoothSessionSpec{Owner: "alice", AppName: "demo", Workload: "demo", AdapterRef: "adapter-a"},
		Status:     appv1alpha1.BluetoothSessionStatus{HolderEpoch: 7},
	}
	r := &BluetoothSessionReconciler{Client: deviceAccessClientBuilder(scheme).WithObjects(podA, podB, grantA, grantB).Build()}
	holder, epoch, message, err := r.desiredBluetoothSessionHolder(t.Context(), session, application, attachment, time.Unix(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if holder != nil || epoch != 7 || message == "" {
		t.Fatalf("holder=%#v epoch=%d message=%q", holder, epoch, message)
	}

	session.Annotations = map[string]string{deviceaccess.SessionEventPodUIDAnnotation: string(podB.UID)}
	holder, epoch, message, err = r.desiredBluetoothSessionHolder(t.Context(), session, application, attachment, time.Unix(201, 0))
	if err != nil {
		t.Fatal(err)
	}
	if holder == nil || holder.PodUID != podB.UID || epoch != 8 || message != "" {
		t.Fatalf("explicit holder=%#v epoch=%d message=%q", holder, epoch, message)
	}
}

func readyBluetoothHolderPod(namespace, name, uid, node string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: types.UID(uid)},
		Spec:       corev1.PodSpec{NodeName: node},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
}

func bluetoothHolderGrant(namespace, name string, pod *corev1.Pod, adapterRef string) *appv1alpha1.DeviceAccessGrant {
	return &appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: appv1alpha1.DeviceAccessGrantSpec{
			Owner: "alice", AppName: "demo", Workload: "demo", PodName: pod.Name, PodUID: pod.UID, Node: pod.Spec.NodeName,
			Adapters: []appv1alpha1.DeviceAccessAdapterGrant{{Ref: adapterRef, Adapter: "hci0", Permissions: []appv1alpha1.DeviceAccessPermission{appv1alpha1.DeviceAccessPermissionAudioCapture}}},
		},
	}
}
