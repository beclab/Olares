package deviceaccess

import (
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess/bindings"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func storeTestGrant(name string, created time.Time, epoch int64) *appv1alpha1.DeviceAccessGrant {
	return &appv1alpha1.DeviceAccessGrant{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "demo-alice", CreationTimestamp: metav1.NewTime(created)},
		Spec: appv1alpha1.DeviceAccessGrantSpec{
			PodName: "demo-1", PodUID: types.UID("pod-uid"), Node: "node-a",
			Capabilities: []appv1alpha1.DeviceAccessCapability{{
				SessionRef: "bt-session", HolderEpoch: epoch, Ref: "audio-1",
				Direction: appv1alpha1.DeviceAccessDirectionCapture, State: appv1alpha1.DeviceAccessCapabilityStateReady,
			}},
		},
	}
}

func TestGrantStoreKeepsReplacementWhenSupersededGrantChangesOrGoes(t *testing.T) {
	store := NewGrantStore()
	created := time.Unix(1_796_600_000, 0)
	superseded := storeTestGrant("dag-old", created, 1)
	replacement := storeTestGrant("dag-new", created.Add(time.Minute), 2)
	store.Upsert(superseded)
	store.Upsert(replacement)
	updates, unsubscribe := store.Subscribe("demo-alice", "pod-uid")
	defer unsubscribe()

	// A late update of the superseded grant must not take the Pod's slot back.
	store.Upsert(superseded)
	if got := store.Get("demo-alice", "pod-uid"); got == nil || got.Name != "dag-new" {
		t.Fatalf("effective grant after superseded update = %v, want dag-new", got)
	}
	wantBindings := []string{bindings.Key("demo-alice", "pod-uid", "bt-session", 2, "audio-1", "capture")}
	if got := store.AudioBindings(); len(got) != 1 || got[0] != wantBindings[0] {
		t.Fatalf("bindings = %v, want only the replacement's %v", got, wantBindings)
	}

	<-updates
	store.Delete("demo-alice", "dag-old")
	select {
	case <-updates:
	default:
		t.Fatal("deleting a grant did not notify the Pod's watchers")
	}
	if got := store.Get("demo-alice", "pod-uid"); got == nil || got.Name != "dag-new" {
		t.Fatalf("deleting the superseded grant removed the replacement: %v", got)
	}

	store.Delete("demo-alice", "dag-new")
	if got := store.Get("demo-alice", "pod-uid"); got != nil {
		t.Fatalf("Pod still has a grant after all were deleted: %v", got.Name)
	}
	if got := store.AudioBindings(); len(got) != 0 {
		t.Fatalf("bindings after deletion = %v", got)
	}
}
