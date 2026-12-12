package provider

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReadyFilesPods(t *testing.T) {
	controller := true
	ready := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "files-a", Namespace: "os-framework", Labels: map[string]string{"app": "files"}, OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "DaemonSet", Name: "files", Controller: &controller}}},
		Spec:       corev1.PodSpec{NodeName: "node"},
		Status:     corev1.PodStatus{PodIP: "192.0.2.10", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
	for name, change := range map[string]func(*corev1.Pod){
		"tenant namespace": func(p *corev1.Pod) { p.Namespace = "user-space-alice" },
		"other owner":      func(p *corev1.Pod) { p.OwnerReferences[0].Name = "other" },
		"unowned":          func(p *corev1.Pod) { p.OwnerReferences = nil },
		"terminating":      func(p *corev1.Pod) { now := metav1.Now(); p.DeletionTimestamp = &now },
		"unready":          func(p *corev1.Pod) { p.Status.Conditions[0].Status = corev1.ConditionFalse },
		"no IP":            func(p *corev1.Pod) { p.Status.PodIP = "" },
		"unscheduled":      func(p *corev1.Pod) { p.Spec.NodeName = "" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := ready.DeepCopy()
			change(bad)
			if got := readyFilesPods([]corev1.Pod{*bad}); len(got) != 0 {
				t.Fatalf("selected ineligible backend: %v", got)
			}
		})
	}
	if got := readyFilesPods([]corev1.Pod{ready})["node"]; got == nil || got.Name != ready.Name {
		t.Fatal("ready Files backend missing")
	}
}
