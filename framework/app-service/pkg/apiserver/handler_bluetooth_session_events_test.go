package apiserver

import (
	"context"
	"errors"
	"testing"
	"time"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestValidateBluetoothSessionEvent(t *testing.T) {
	event := BluetoothSessionEventRequest{
		Sequence: 1, Operation: "connect", AdapterRef: "devices.bytetrade.io/bluetooth-p-1",
		Adapter: "hci0", Address: "80:e4:02:15:90:d0", RequestedAt: time.Now(),
	}
	if err := validateBluetoothSessionEvent(&event); err != nil {
		t.Fatalf("expected valid event: %v", err)
	}
	if event.Address != "80:E4:02:15:90:D0" {
		t.Fatalf("address was not normalized: %q", event.Address)
	}

	event.Operation = "trust"
	if err := validateBluetoothSessionEvent(&event); err == nil {
		t.Fatal("expected unsupported operation to be rejected")
	}
}

func TestPersistBluetoothSessionEventSequence(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	handler := &Handler{ctrlClient: fake.NewClientBuilder().WithScheme(scheme).Build()}
	grant := &bluetoothSessionGrant{
		Application: &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Owner: "alice", Name: "homeassistant", Namespace: "homeassistant-alice"}},
		Attachment:  &appv1alpha1.Attachment{Type: "device.bluetooth"},
		Pod:         &corev1.Pod{ObjectMeta: objectMetaWithUID("homeassistant-alice", "homeassistant-0", "pod-uid")},
		Workload:    "homeassistant",
	}
	event := &BluetoothSessionEventRequest{
		Sequence: 2, Operation: "connect", AdapterRef: "devices.bytetrade.io/bluetooth-p-1",
		Adapter: "hci0", Address: "80:E4:02:15:90:D0", RequestedAt: time.Now(),
	}
	first, err := handler.persistBluetoothSessionEvent(context.Background(), grant, event)
	if err != nil {
		t.Fatalf("persist first event: %v", err)
	}
	second, err := handler.persistBluetoothSessionEvent(context.Background(), grant, event)
	if err != nil {
		t.Fatalf("repeat event: %v", err)
	}
	if !second.Idempotent || second.SessionID != first.SessionID {
		t.Fatalf("expected idempotent repeat, got %#v", second)
	}

	event.Sequence = 1
	if _, err := handler.persistBluetoothSessionEvent(context.Background(), grant, event); !errors.Is(err, errStaleBluetoothSequence) {
		t.Fatalf("expected stale sequence error, got %v", err)
	}

	event.Sequence = 2
	event.Operation = "remove"
	if _, err := handler.persistBluetoothSessionEvent(context.Background(), grant, event); !errors.Is(err, errConflictingBluetoothSequence) {
		t.Fatalf("expected conflicting sequence error, got %v", err)
	}

	grant.Pod.UID = types.UID("replacement-pod-uid")
	event.Sequence = 1
	event.Operation = "connect"
	if result, err := handler.persistBluetoothSessionEvent(context.Background(), grant, event); err != nil || result.Idempotent {
		t.Fatalf("replacement pod must start a new sequence epoch: result=%#v err=%v", result, err)
	}
}

func objectMetaWithUID(namespace, name, uid string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: namespace, Name: name, UID: types.UID(uid)}
}
