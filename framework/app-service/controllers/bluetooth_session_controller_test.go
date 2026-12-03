package controllers

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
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
				Permissions: []string{appv1alpha1.AttachmentPermissionAudioCapture, appv1alpha1.AttachmentPermissionGamepadInput},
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
		Gamepad: []deviceinventory.Item{{
			ResourceName: "devices.bytetrade.io/gamepad-bt-s-pad", Transport: "bluetooth", ParentRef: parentRef,
			Online: true, Selectable: true,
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
			Owner: "alice", AppName: "homeassistant", Workload: "homeassistant", PodUID: podUID,
			AdapterRef: adapterRef, Adapter: "hci0", Address: address,
		},
	}
	r := &BluetoothSessionReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(application, pod, node).Build()}
	status, err := r.desiredBluetoothSessionStatus(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	if status.Phase != appv1alpha1.BluetoothSessionPhaseConnected || status.PeripheralRef != parentRef || !status.Paired || !status.Connected || !status.ServicesResolved {
		t.Fatalf("status = %#v", status)
	}
	if len(status.Capabilities) != 2 {
		t.Fatalf("capabilities = %#v", status.Capabilities)
	}
	if status.Capabilities[0].Type != "device.audio" || status.Capabilities[0].Direction != "capture" || status.Capabilities[0].State != appv1alpha1.BluetoothCapabilityStateReady {
		t.Fatalf("audio capability = %#v", status.Capabilities[0])
	}
	if status.Capabilities[1].Type != "device.gamepad" || status.Capabilities[1].Direction != "input" {
		t.Fatalf("gamepad capability = %#v", status.Capabilities[1])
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
	r := &BluetoothSessionReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(application).Build()}
	status, err := r.desiredBluetoothSessionStatus(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	if status.Phase != appv1alpha1.BluetoothSessionPhaseRevoked {
		t.Fatalf("status = %#v", status)
	}
}
