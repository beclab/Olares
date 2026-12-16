package deviceaccess

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestBuildGrantSpecRequiresLiveInventoryAndPermission(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "demo-1", Namespace: "demo-alice", UID: types.UID("pod-uid")}, Spec: corev1.PodSpec{NodeName: "node-a"}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Name: "demo", Owner: "alice"}}
	attachments := []appv1alpha1.Attachment{{
		Workload: "demo", Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a",
		Permissions: []string{appv1alpha1.AttachmentPermissionAudioCapture},
	}}
	sessions := []appv1alpha1.BluetoothSession{{
		ObjectMeta: metav1.ObjectMeta{Name: "bt-session"},
		Spec: appv1alpha1.BluetoothSessionSpec{
			Owner: "alice", AppName: "demo", Workload: "demo",
			AdapterRef: attachments[0].Ref, Adapter: "hci0", Address: "93:bd:9a:61:cd:dd",
		},
		Status: appv1alpha1.BluetoothSessionStatus{Holder: &appv1alpha1.BluetoothSessionHolderStatus{PodUID: pod.UID}, HolderEpoch: 3, Capabilities: []appv1alpha1.BluetoothCapabilityStatus{
			{Type: "device.audio", Direction: "capture", Ref: "devices.bytetrade.io/audio-bt-s-1", State: appv1alpha1.BluetoothCapabilityStateReady},
			{Type: "device.audio", Direction: "playback", Ref: "devices.bytetrade.io/audio-bt-s-1", State: appv1alpha1.BluetoothCapabilityStateReady},
		}},
	}}
	inventory := deviceinventory.Inventory{
		Bluetooth: []deviceinventory.Item{{ResourceName: attachments[0].Ref, Adapter: "hci0", Online: true, Selectable: true}},
		Audio: []deviceinventory.Item{{
			ResourceName: "devices.bytetrade.io/audio-bt-s-1", Transport: "bluetooth", AdapterRef: attachments[0].Ref,
			Address: "93:BD:9A:61:CD:DD", Online: true, Selectable: true, Backend: "pipewire", Profiles: []string{"headset-head-unit"},
		}},
	}

	spec := BuildGrantSpec(pod, "demo", application, attachments, sessions, inventory)
	if len(spec.Adapters) != 1 || spec.Adapters[0].Adapter != "hci0" {
		t.Fatalf("adapters = %#v", spec.Adapters)
	}
	if len(spec.Capabilities) != 1 || spec.Capabilities[0].Direction != appv1alpha1.DeviceAccessDirectionCapture {
		t.Fatalf("capabilities = %#v", spec.Capabilities)
	}
	if spec.Capabilities[0].SessionRef != "bt-session" || spec.Capabilities[0].HolderEpoch != 3 {
		t.Fatalf("capability holder binding = %#v", spec.Capabilities[0])
	}

	otherPod := pod.DeepCopy()
	otherPod.UID = types.UID("other-pod")
	otherSpec := BuildGrantSpec(otherPod, "demo", application, attachments, sessions, inventory)
	if len(otherSpec.Capabilities) != 0 {
		t.Fatalf("capability leaked to non-holder: %#v", otherSpec.Capabilities)
	}

	inventory.Bluetooth[0].Online = false
	spec = BuildGrantSpec(pod, "demo", application, attachments, sessions, inventory)
	if len(spec.Adapters) != 0 || len(spec.Capabilities) != 0 {
		t.Fatalf("offline adapter produced grant: %#v", spec)
	}
}
