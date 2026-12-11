package utils

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestGetPendingKindAfterPodRecreation(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "vllm-1", Namespace: "vllm-shared", UID: "new-uid"}}
	for _, tc := range []struct {
		name      string
		namespace string
		uid       types.UID
		want      string
	}{
		{"old instance", pod.Namespace, "old-uid", ""},
		{"other namespace", "other-shared", pod.UID, ""},
		{"current instance", pod.Namespace, pod.UID, PendingKindInSufficientGPU},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := &corev1.Event{
				ObjectMeta:     metav1.ObjectMeta{Name: "gpu-warning", Namespace: tc.namespace},
				InvolvedObject: corev1.ObjectReference{Kind: "Pod", Namespace: tc.namespace, Name: pod.Name, UID: tc.uid},
				Reason:         PendingKindInSufficientGPU,
			}
			c := fake.NewClientBuilder().WithObjects(event).
				WithIndex(&corev1.Event{}, EventInvolvedObjectUIDField, func(obj client.Object) []string {
					return []string{string(obj.(*corev1.Event).InvolvedObject.UID)}
				}).Build()
			got, err := GetPendingKind(c, pod)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("GetPendingKind() = %q, want %q", got, tc.want)
			}
		})
	}
}
