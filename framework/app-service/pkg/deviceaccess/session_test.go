package deviceaccess

import (
	"context"
	"errors"
	"testing"
	"time"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appfake "github.com/beclab/api/pkg/generated/clientset/versioned/fake"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestSessionEventSequenceRestartsForReplacementPod(t *testing.T) {
	client := appfake.NewSimpleClientset()
	writer := &KubernetesSessionEventWriter{Client: client.AppV1alpha1()}
	grant := &appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Namespace: "demo-alice"},
		Spec: appv1alpha1.DeviceAccessGrantSpec{
			Owner: "alice", AppName: "demo", Workload: "demo", PodUID: types.UID("old-pod"),
		},
	}
	event := Request{
		Sequence: 5, Action: "connect", AdapterRef: "adapter-a", Adapter: "hci0",
		Address: "93:BD:9A:61:CD:DD", RequestedAt: time.Unix(100, 0),
	}
	if _, err := writer.Persist(context.Background(), grant, event); err != nil {
		t.Fatal(err)
	}

	grant.Spec.PodUID = types.UID("replacement-pod")
	event.Sequence = 1
	event.RequestedAt = time.Unix(200, 0)
	if _, err := writer.Persist(context.Background(), grant, event); err != nil {
		t.Fatalf("replacement Pod could not start a new event sequence: %v", err)
	}

	name := BluetoothSessionName("alice", "demo", "demo", "adapter-a", event.Address)
	session, err := client.AppV1alpha1().BluetoothSessions(grant.Namespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if session.Spec.Owner != "alice" || session.Spec.Workload != "demo" {
		t.Fatalf("durable session identity changed: %#v", session.Spec)
	}
	if session.Annotations[SessionEventPodUIDAnnotation] != "replacement-pod" || session.Annotations[SessionSequenceAnnotation] != "1" {
		t.Fatalf("replacement event cursor was not recorded: %#v", session.Annotations)
	}
}

func TestSessionEventFromAnotherPodMustBeNewer(t *testing.T) {
	client := appfake.NewSimpleClientset()
	writer := &KubernetesSessionEventWriter{Client: client.AppV1alpha1()}
	grantFor := func(podUID string) *appv1alpha1.DeviceAccessGrant {
		return &appv1alpha1.DeviceAccessGrant{
			ObjectMeta: metav1.ObjectMeta{Namespace: "demo-alice"},
			Spec:       appv1alpha1.DeviceAccessGrantSpec{Owner: "alice", AppName: "demo", Workload: "demo", PodUID: types.UID(podUID)},
		}
	}
	event := func(sequence int64, requestedAt int64) Request {
		return Request{
			Sequence: sequence, Action: "connect", AdapterRef: "adapter-a", Adapter: "hci0",
			Address: "93:BD:9A:61:CD:DD", RequestedAt: time.Unix(requestedAt, 0),
		}
	}
	holder := func() string {
		name := BluetoothSessionName("alice", "demo", "demo", "adapter-a", "93:BD:9A:61:CD:DD")
		session, err := client.AppV1alpha1().BluetoothSessions("demo-alice").Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return session.Annotations[SessionEventPodUIDAnnotation]
	}

	if _, err := writer.Persist(context.Background(), grantFor("new-pod"), event(1, 200)); err != nil {
		t.Fatal(err)
	}
	// A delayed event from the replaced Pod carries a high sequence of its own
	// but happened before the replacement's event.
	if _, err := writer.Persist(context.Background(), grantFor("old-pod"), event(40, 150)); !errors.Is(err, ErrSupersededSessionEvent) {
		t.Fatalf("delayed event from a replaced Pod: err=%v, want ErrSupersededSessionEvent", err)
	}
	if got := holder(); got != "new-pod" {
		t.Fatalf("delayed event moved the session to %q", got)
	}

	if _, err := writer.Persist(context.Background(), grantFor("replica-b"), event(1, 300)); err != nil {
		t.Fatalf("newer event from another replica was rejected: %v", err)
	}
	if got := holder(); got != "replica-b" {
		t.Fatalf("newer event did not move the session, holder=%q", got)
	}
}
