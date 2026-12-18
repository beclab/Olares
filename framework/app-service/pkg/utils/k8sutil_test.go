package utils

import (
	"testing"

	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestResolveOlaresName(t *testing.T) {
	name, err := ResolveOlaresName(t.Context(), nil, "Alice@Custom.Example")
	if err != nil || name != "alice@custom.example" {
		t.Fatalf("qualified name = %q, %v", name, err)
	}
	scheme := runtime.NewScheme()
	if err := sysv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ domain, want string }{
		{"olares.cn", "alice@olares.cn"},
		{"", ""},
	} {
		terminus := &sysv1alpha1.Terminus{ObjectMeta: metav1.ObjectMeta{Name: "terminus"}}
		terminus.Spec.Settings = map[string]string{"domainName": tc.domain}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(terminus).Build()
		name, err := ResolveOlaresName(t.Context(), c, "Alice")
		if string(name) != tc.want || (err != nil) != (tc.domain == "") {
			t.Fatalf("short name with domain %q = %q, %v", tc.domain, name, err)
		}
	}
}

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
