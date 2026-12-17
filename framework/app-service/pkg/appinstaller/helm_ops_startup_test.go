package appinstaller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/errcode"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestWaitForStartUp_DeadlineReturnsError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(2 * time.Millisecond)

	ok, err := (&HelmOps{
		ctx: ctx,
		app: &appcfg.ApplicationConfig{AppName: "gcont"},
	}).WaitForStartUp()
	if ok || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ok=%v err=%v, want context deadline", ok, err)
	}
}

func TestStartupPendingErr(t *testing.T) {
	unschedulable := []corev1.PodCondition{{
		Type:    corev1.PodScheduled,
		Status:  corev1.ConditionFalse,
		Reason:  corev1.PodReasonUnschedulable,
		Message: "0/1 nodes are available: 1 node(s) didn't match Pod's node affinity/selector",
	}}
	scheduled := []corev1.PodCondition{{
		Type:   corev1.PodScheduled,
		Status: corev1.ConditionTrue,
	}}

	cases := []struct {
		name       string
		phase      corev1.PodPhase
		conditions []corev1.PodCondition
		pendingFor time.Duration
		serverSide bool
		init       []corev1.ContainerStatus
		want       error
	}{
		{
			name:       "unschedulable pending returns immediately",
			phase:      corev1.PodPending,
			conditions: unschedulable,
			pendingFor: time.Second,
			want:       errcode.ErrPodPending,
		},
		{
			name:       "unschedulable server pod returns the server-side sentinel",
			phase:      corev1.PodPending,
			conditions: unschedulable,
			pendingFor: time.Second,
			serverSide: true,
			want:       errcode.ErrServerSidePodPending,
		},
		{
			name:       "scheduled pending keeps waiting while the image pulls",
			phase:      corev1.PodPending,
			conditions: scheduled,
			pendingFor: time.Minute,
		},
		{
			name:       "pending without a schedule decision keeps waiting",
			phase:      corev1.PodPending,
			pendingFor: time.Minute,
		},
		{
			name:       "pending for more than 1 minute still fails",
			phase:      corev1.PodPending,
			conditions: scheduled,
			pendingFor: time.Minute + time.Second,
			want:       errcode.ErrPodPending,
		},
		{
			name:       "running init container keeps the pod pending without failing",
			phase:      corev1.PodPending,
			conditions: scheduled,
			pendingFor: 10 * time.Minute,
			init: []corev1.ContainerStatus{{
				Name:  "dependencies",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			}},
		},
		{
			name:       "pod initializing keeps waiting",
			phase:      corev1.PodPending,
			conditions: scheduled,
			pendingFor: 10 * time.Minute,
			init: []corev1.ContainerStatus{{
				Name: "dependencies",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
					Reason: "PodInitializing",
				}},
			}},
		},
		{
			name:       "running pod is not a pending failure",
			phase:      corev1.PodRunning,
			conditions: scheduled,
			pendingFor: time.Hour,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "gcont"},
				Status: corev1.PodStatus{
					Phase:                 tc.phase,
					Conditions:            tc.conditions,
					InitContainerStatuses: tc.init,
				},
			}
			err := startupPendingErr(pod, tc.pendingFor, tc.serverSide)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			// A scheduler rejection carries the scheduler's message.
			if len(tc.conditions) > 0 && tc.conditions[0].Reason == corev1.PodReasonUnschedulable &&
				!strings.Contains(err.Error(), tc.conditions[0].Message) {
				t.Fatalf("err = %q, want it to include %q", err, tc.conditions[0].Message)
			}
		})
	}
}

func TestStartupPendingWhileMemoryPressureTaintClears(t *testing.T) {
	created := time.Now()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{CreationTimestamp: metav1.NewTime(created)},
		Status: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable,
			Message: "1 node(s) had untolerated taint {node.kubernetes.io/memory-pressure: }",
		}}},
	}
	if err := startupPendingErr(pod, 5*time.Minute+10*time.Second, false); err != nil {
		t.Fatalf("aborted during pressure recovery: %v", err)
	}
	if err := startupPendingErr(pod, 6*time.Minute, true); !errors.Is(err, errcode.ErrServerSidePodPending) ||
		!strings.Contains(err.Error(), pod.Status.Conditions[0].Message) {
		t.Fatalf("persistently blocked pod: %v", err)
	}
	pod.Status.Conditions[0] = corev1.PodCondition{
		Type: corev1.PodScheduled, Status: corev1.ConditionTrue,
		LastTransitionTime: metav1.NewTime(created.Add(5*time.Minute + 10*time.Second)),
	}
	if err := startupPendingErr(pod, 5*time.Minute+20*time.Second, false); err != nil {
		t.Fatalf("aborted container startup immediately after placement: %v", err)
	}
	if err := startupPendingErr(pod, 7*time.Minute, false); err != errcode.ErrPodPending {
		t.Fatalf("expected normal post-placement startup timeout, got %v", err)
	}
}
