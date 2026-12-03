package apiserver

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestBuildBluetoothAudioAuthorizationsRequiresPodSessionAndPermission(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: types.UID("pod-a")}, Spec: corev1.PodSpec{NodeName: "node-a"}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Owner: "owner", Name: "homeassistant"}}
	attachment := appv1alpha1.Attachment{
		Workload: "homeassistant", Type: "device.bluetooth", Node: "node-a", Ref: "adapter-a",
		Permissions: []string{appv1alpha1.AttachmentPermissionAudioCapture},
	}
	inventory := deviceinventory.Inventory{
		Bluetooth: []deviceinventory.Item{{ResourceName: "adapter-a", Adapter: "hci0"}},
		Audio: []deviceinventory.Item{{
			ResourceName: "audio-a", Transport: "bluetooth", AdapterRef: "adapter-a", Address: "80:E4:02:15:90:D0",
			Backend: "pulseaudio", SessionManager: "pulseaudio", Profiles: []string{"headset-head-unit"}, Online: true, Selectable: true,
		}},
	}
	session := appv1alpha1.BluetoothSession{
		Spec: appv1alpha1.BluetoothSessionSpec{
			Owner: "owner", AppName: "homeassistant", Workload: "homeassistant", PodUID: pod.UID,
			AdapterRef: "adapter-a", Adapter: "hci0", Address: "80:E4:02:15:90:D0",
		},
		Status: appv1alpha1.BluetoothSessionStatus{Capabilities: []appv1alpha1.BluetoothCapabilityStatus{{
			Type: "device.audio", Direction: "capture", Ref: "audio-a", State: appv1alpha1.BluetoothCapabilityStateReady,
		}}},
	}

	result := buildBluetoothAudioAuthorizations(pod, "homeassistant", application, []appv1alpha1.Attachment{attachment}, []appv1alpha1.BluetoothSession{session}, inventory)
	if len(result.Adapters) != 1 || result.Adapters[0].Adapter != "hci0" || len(result.Capabilities) != 1 {
		t.Fatalf("authorization=%#v", result)
	}
	capability := result.Capabilities[0]
	if capability.Ref != "audio-a" || capability.Direction != "capture" || capability.Backend != "pulseaudio" {
		t.Fatalf("capability=%#v", capability)
	}

	session.Spec.PodUID = types.UID("other-pod")
	result = buildBluetoothAudioAuthorizations(pod, "homeassistant", application, []appv1alpha1.Attachment{attachment}, []appv1alpha1.BluetoothSession{session}, inventory)
	if len(result.Capabilities) != 0 {
		t.Fatalf("other Pod capability leaked: %#v", result.Capabilities)
	}
}

func TestBuildBluetoothAudioAuthorizationsReturnsDormantGrant(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: types.UID("pod-a")}, Spec: corev1.PodSpec{NodeName: "node-a"}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Owner: "owner", Name: "homeassistant"}}
	attachment := appv1alpha1.Attachment{
		Workload: "homeassistant", Type: "device.bluetooth", Node: "node-a", Ref: "adapter-a",
		Permissions: []string{appv1alpha1.AttachmentPermissionAudioCapture},
	}
	result := buildBluetoothAudioAuthorizations(pod, "homeassistant", application, []appv1alpha1.Attachment{attachment}, nil, deviceinventory.Inventory{
		Bluetooth: []deviceinventory.Item{{ResourceName: "adapter-a", Adapter: "hci0"}},
	})
	if len(result.Adapters) != 1 || len(result.Capabilities) != 0 {
		t.Fatalf("dormant authorization=%#v", result)
	}
}
