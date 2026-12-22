package podhealth

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func waitingPod(name, container, reason string, restarts int32) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: container}}},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         container,
				RestartCount: restarts,
				State:        corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}},
			}},
		},
	}
}

func TestRun_PodStatusTiers(t *testing.T) {
	tests := []struct {
		name       string
		pods       []corev1.Pod
		wantOK     bool
		wantReason string
	}{
		{"empty", nil, false, ""},
		{"image pull backoff", []corev1.Pod{waitingPod("p", "c", "ImagePullBackOff", 0)}, true, ReasonImagePull},
		{"err image pull", []corev1.Pod{waitingPod("p", "c", "ErrImagePull", 0)}, true, ReasonImagePull},
		{"invalid image", []corev1.Pod{waitingPod("p", "c", "InvalidImageName", 0)}, true, ReasonImagePull},
		{"create container config error", []corev1.Pod{waitingPod("p", "c", "CreateContainerConfigError", 0)}, true, ReasonContainerConfig},
		{"create container error", []corev1.Pod{waitingPod("p", "c", "CreateContainerError", 0)}, true, ReasonContainerConfig},
		{"run container error", []corev1.Pod{waitingPod("p", "c", "RunContainerError", 0)}, true, ReasonContainerConfig},
		{"crashloop below threshold", []corev1.Pod{waitingPod("p", "c", "CrashLoopBackOff", 4)}, false, ""},
		{"crashloop at threshold", []corev1.Pod{waitingPod("p", "c", "CrashLoopBackOff", 5)}, true, ReasonCrashLoop},
		{"container creating is not unrecoverable", []corev1.Pod{waitingPod("p", "c", "ContainerCreating", 0)}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sig, ok := Run(Input{Pods: tt.pods})
			if ok != tt.wantOK {
				t.Fatalf("Run ok = %v, want %v", ok, tt.wantOK)
			}
			if ok && sig.Reason != tt.wantReason {
				t.Fatalf("Run reason = %q, want %q", sig.Reason, tt.wantReason)
			}
			if ok && sig.Grace != HardErrorGrace {
				t.Fatalf("Run grace = %v, want %v", sig.Grace, HardErrorGrace)
			}
		})
	}
}

// crashLoopPod is one container between two CrashLoopBackOff waits: it
// is running or has just exited, so it is not Waiting.
func crashLoopPod(policy corev1.RestartPolicy, restarts int32, state corev1.ContainerState, last *corev1.ContainerStateTerminated, ready bool) corev1.Pod {
	cs := corev1.ContainerStatus{Name: "c", RestartCount: restarts, State: state, Ready: ready}
	if last != nil {
		cs.LastTerminationState = corev1.ContainerState{Terminated: last}
	}
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p"},
		Spec:       corev1.PodSpec{RestartPolicy: policy, Containers: []corev1.Container{{Name: "c"}}},
		Status:     corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{cs}},
	}
}

func exited(code int32, at time.Time) *corev1.ContainerStateTerminated {
	reason := "Completed"
	if code != 0 {
		reason = "Error"
	}
	return &corev1.ContainerStateTerminated{ExitCode: code, Reason: reason, FinishedAt: metav1.NewTime(at)}
}

// After each back-off the kubelet starts the container; it runs, exits,
// and stays Terminated until the next sync writes CrashLoopBackOff
// again (about 12s on a real node). Those ticks must keep reporting the
// crash loop, or the grace window restarts every cycle. Back-off caps
// at 5 minutes, the same as HardErrorGrace, so the signal would never
// outlast its grace.
func TestRun_CrashLoopBetweenBackOffs(t *testing.T) {
	now := time.Date(2026, 12, 17, 3, 4, 30, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	running := func(d time.Duration) corev1.ContainerState {
		return corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(ago(d))}}
	}
	terminated := func(t *corev1.ContainerStateTerminated) corev1.ContainerState {
		return corev1.ContainerState{Terminated: t}
	}

	tests := []struct {
		name   string
		pod    corev1.Pod
		wantOK bool
	}{
		{"just exited with code 0",
			crashLoopPod(corev1.RestartPolicyAlways, 12, terminated(exited(0, ago(12*time.Second))), exited(0, ago(5*time.Minute)), false), true},
		{"just exited with an error",
			crashLoopPod("", 6, terminated(exited(1, ago(3*time.Second))), nil, false), true},
		{"exit time not reported yet",
			crashLoopPod(corev1.RestartPolicyAlways, 6, terminated(&corev1.ContainerStateTerminated{Reason: "Completed"}), nil, false), true},
		{"running again, not ready, crashed 30s ago",
			crashLoopPod(corev1.RestartPolicyAlways, 6, running(20*time.Second), exited(1, ago(30*time.Second)), false), true},
		{"just started after a 5 minute back-off",
			crashLoopPod(corev1.RestartPolicyAlways, 6, running(0), exited(1, ago(5*time.Minute)), false), true},
		{"this attempt has been up for 2 minutes",
			crashLoopPod(corev1.RestartPolicyAlways, 6, running(2*time.Minute), exited(1, ago(4*time.Minute)), false), false},
		{"below the restart threshold",
			crashLoopPod(corev1.RestartPolicyAlways, 4, terminated(exited(1, ago(3*time.Second))), nil, false), false},
		{"recovered and ready",
			crashLoopPod(corev1.RestartPolicyAlways, 6, running(20*time.Second), exited(1, ago(30*time.Second)), true), false},
		{"running for longer than the back-off cap since the last crash",
			crashLoopPod(corev1.RestartPolicyAlways, 6, running(7*time.Minute), exited(1, ago(7*time.Minute)), false), false},
		{"exited long ago",
			crashLoopPod(corev1.RestartPolicyAlways, 6, terminated(exited(1, ago(7*time.Minute))), nil, false), false},
		{"OnFailure job that finally succeeded",
			crashLoopPod(corev1.RestartPolicyOnFailure, 6, terminated(exited(0, ago(3*time.Second))), exited(1, ago(time.Minute)), false), false},
		{"OnFailure job that failed again",
			crashLoopPod(corev1.RestartPolicyOnFailure, 6, terminated(exited(1, ago(3*time.Second))), nil, false), true},
		{"restartPolicy Never",
			crashLoopPod(corev1.RestartPolicyNever, 6, terminated(exited(1, ago(3*time.Second))), nil, false), false},
		{"waiting for another reason",
			crashLoopPod(corev1.RestartPolicyAlways, 6, corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}, exited(1, ago(30*time.Second)), false), false},
		{"running with no exit on record",
			crashLoopPod(corev1.RestartPolicyAlways, 6, running(20*time.Second), nil, false), false},
		{"running, last exit time missing",
			crashLoopPod(corev1.RestartPolicyAlways, 6, running(20*time.Second), &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 1}, false), false},
		{"no state reported",
			crashLoopPod(corev1.RestartPolicyAlways, 6, corev1.ContainerState{}, nil, false), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sig, ok := Run(Input{Pods: []corev1.Pod{tt.pod}, Now: now})
			if ok != tt.wantOK {
				t.Fatalf("Run ok = %v (%+v), want %v", ok, sig, tt.wantOK)
			}
			if ok && (sig.Reason != ReasonCrashLoop || sig.Grace != HardErrorGrace) {
				t.Fatalf("Run = %+v, want reason %s with grace %s", sig, ReasonCrashLoop, HardErrorGrace)
			}
		})
	}
}

// An init container is rerun until it exits 0, whatever the pod's
// restartPolicy. One that has succeeded stays Terminated for good.
func TestRun_CrashLoopInitContainer(t *testing.T) {
	now := time.Date(2026, 12, 17, 3, 4, 30, 0, time.UTC)
	initPod := func(code int32, sidecar bool) corev1.Pod {
		c := corev1.Container{Name: "init"}
		if sidecar {
			always := corev1.ContainerRestartPolicyAlways
			c.RestartPolicy = &always
		}
		return corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "p"},
			Spec:       corev1.PodSpec{RestartPolicy: corev1.RestartPolicyAlways, InitContainers: []corev1.Container{c}},
			Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{
				Name:         "init",
				RestartCount: 6,
				State:        corev1.ContainerState{Terminated: exited(code, now.Add(-3*time.Second))},
			}}},
		}
	}
	for _, tc := range []struct {
		name    string
		code    int32
		sidecar bool
		wantOK  bool
	}{
		{"failed init container is rerun", 1, false, true},
		{"succeeded init container is done", 0, false, false},
		{"sidecar init container restarts after exit 0", 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := Run(Input{Pods: []corev1.Pod{initPod(tc.code, tc.sidecar)}, Now: now}); ok != tc.wantOK {
				t.Fatalf("Run ok = %v, want %v", ok, tc.wantOK)
			}
		})
	}

	// An init container stays unready until it exits 0. One that has
	// already been running for minutes is this attempt, not the gap
	// between back-offs.
	runningInit := initPod(1, false)
	runningInit.Status.InitContainerStatuses[0].State = corev1.ContainerState{
		Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now.Add(-2 * time.Minute))},
	}
	runningInit.Status.InitContainerStatuses[0].LastTerminationState = corev1.ContainerState{
		Terminated: exited(1, now.Add(-4*time.Minute)),
	}
	if _, ok := Run(Input{Pods: []corev1.Pod{runningInit}, Now: now}); ok {
		t.Fatal("init container running for 2 minutes still counted as crash looping")
	}
}

// One back-off cycle as seen on 197 for stopinit: the grace window
// opened in CrashLoopBackOff must survive the run and exit in between.
func TestRun_CrashLoopCycleKeepsGraceWindow(t *testing.T) {
	now := time.Date(2026, 12, 17, 3, 4, 24, 0, time.UTC)
	cycle := []corev1.ContainerStatus{
		{Name: "c", RestartCount: 11, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
			LastTerminationState: corev1.ContainerState{Terminated: exited(0, now.Add(-5*time.Minute))}},
		{Name: "c", RestartCount: 12, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now)}},
			LastTerminationState: corev1.ContainerState{Terminated: exited(0, now.Add(-5*time.Minute))}},
		{Name: "c", RestartCount: 12, State: corev1.ContainerState{Terminated: exited(0, now)},
			LastTerminationState: corev1.ContainerState{Terminated: exited(0, now.Add(-5*time.Minute))}},
		{Name: "c", RestartCount: 12, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
			LastTerminationState: corev1.ContainerState{Terminated: exited(0, now)}},
	}
	var g GraceTracker
	for i, cs := range cycle {
		pod := corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "p"},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c"}}},
			Status:     corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{cs}},
		}
		sig, ok := Run(Input{Pods: []corev1.Pod{pod}, Now: now.Add(time.Duration(i) * 6 * time.Second)})
		if !ok {
			t.Fatalf("tick %d (%+v): crash loop not detected; the grace window would restart", i, cs.State)
		}
		if _, _, started := g.Observe(sig, ok); started != (i == 0) {
			t.Fatalf("tick %d: started = %v; only the first tick may open the window", i, started)
		}
	}
}

func TestRun_Unschedulable(t *testing.T) {
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p"},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{
				Type:    corev1.PodScheduled,
				Status:  corev1.ConditionFalse,
				Reason:  corev1.PodReasonUnschedulable,
				Message: "0/3 nodes available",
			}},
		},
	}
	sig, ok := Run(Input{Pods: []corev1.Pod{pod}})
	if !ok || sig.Reason != ReasonUnschedulable {
		t.Fatalf("expected unschedulable hit, got ok=%v reason=%q", ok, sig.Reason)
	}
}

func TestRun_InitContainer(t *testing.T) {
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p"},
		Status: corev1.PodStatus{
			InitContainerStatuses: []corev1.ContainerStatus{{
				Name:  "init",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
			}},
		},
	}
	if _, ok := Run(Input{Pods: []corev1.Pod{pod}}); !ok {
		t.Fatal("expected init container ImagePullBackOff to be a hit")
	}
}

func TestRun_PermanentMount(t *testing.T) {
	now := time.Now()
	mkEvent := func(reason, msg string, age time.Duration) corev1.Event {
		return corev1.Event{
			InvolvedObject: corev1.ObjectReference{Name: "p"},
			Reason:         reason,
			Message:        msg,
			LastTimestamp:  metav1.NewTime(now.Add(-age)),
		}
	}
	// A pod that has not started any container, so the mount checker inspects
	// its events.
	stuckPod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c"}}},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "c",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}},
			}},
		},
	}
	run := func(events []corev1.Event) (Signal, bool) {
		return Run(Input{
			Pods:        []corev1.Pod{stuckPod},
			Now:         now,
			FetchEvents: func(corev1.Pod) ([]corev1.Event, error) { return events, nil },
		})
	}

	t.Run("graced failure has mount grace", func(t *testing.T) {
		sig, ok := run([]corev1.Event{mkEvent("FailedMount", `secret "s" not found`, 10*time.Second)})
		if !ok || sig.Reason != ReasonPermanentMount || sig.Grace != MountFailureGrace {
			t.Fatalf("expected graced mount, got ok=%v reason=%q grace=%v", ok, sig.Reason, sig.Grace)
		}
	})

	t.Run("hostpath failure is immediate", func(t *testing.T) {
		sig, ok := run([]corev1.Event{mkEvent("FailedMount", `hostPath type check failed: /dev/ttyUSB0 is not a character device`, 10*time.Second)})
		if !ok || sig.Grace != 0 {
			t.Fatalf("expected immediate mount (grace 0), got ok=%v grace=%v", ok, sig.Grace)
		}
	})

	t.Run("stale event ignored", func(t *testing.T) {
		if _, ok := run([]corev1.Event{mkEvent("FailedMount", `secret "s" not found`, 10*time.Minute)}); ok {
			t.Fatal("expected stale FailedMount to be ignored")
		}
	})

	t.Run("nil FetchEvents skips mount tier", func(t *testing.T) {
		if _, ok := Run(Input{Pods: []corev1.Pod{stuckPod}, Now: now}); ok {
			t.Fatal("expected no hit when FetchEvents is nil")
		}
	})

	// Regression: a pod with init containers blocked on volume mounting reports
	// every container as PodInitializing, never ContainerCreating. Gating the
	// event scan on ContainerCreating missed this entirely.
	t.Run("init-container pod stuck in PodInitializing is scanned", func(t *testing.T) {
		initializing := func(name string) corev1.ContainerStatus {
			return corev1.ContainerStatus{
				Name:  name,
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}},
			}
		}
		pod := corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "homeassistant-557f6444f-fb4d6"},
			Spec: corev1.PodSpec{
				InitContainers: []corev1.Container{{Name: "check-auth"}},
				Containers:     []corev1.Container{{Name: "homeassistant"}},
			},
			Status: corev1.PodStatus{
				Phase:                 corev1.PodPending,
				InitContainerStatuses: []corev1.ContainerStatus{initializing("check-auth")},
				ContainerStatuses:     []corev1.ContainerStatus{initializing("homeassistant")},
			},
		}
		events := []corev1.Event{mkEvent("FailedMount",
			`MountVolume.SetUp failed for volume "usb-device" : hostPath type check failed: /dev/ttyUSB0 is not a character device`,
			63*time.Second)}
		sig, ok := Run(Input{
			Pods:        []corev1.Pod{pod},
			Now:         now,
			FetchEvents: func(corev1.Pod) ([]corev1.Event, error) { return events, nil },
		})
		if !ok || sig.Reason != ReasonPermanentMount || sig.Grace != 0 {
			t.Fatalf("expected immediate permanent-mount hit, got ok=%v reason=%q grace=%v", ok, sig.Reason, sig.Grace)
		}
	})

	t.Run("pod with a running container is skipped", func(t *testing.T) {
		pod := corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "p"},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c"}}},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				ContainerStatuses: []corev1.ContainerStatus{{
					Name:  "c",
					State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				}},
			},
		}
		called := false
		_, ok := Run(Input{
			Pods: []corev1.Pod{pod},
			Now:  now,
			FetchEvents: func(corev1.Pod) ([]corev1.Event, error) {
				called = true
				return nil, nil
			},
		})
		if ok || called {
			t.Fatalf("expected running-container pod to be skipped, ok=%v fetched=%v", ok, called)
		}
	})
}

func TestClassifyMountFailure(t *testing.T) {
	tests := []struct {
		name string
		msg  string
		want mountKind
	}{
		{"secret not found is graced", `MountVolume.SetUp failed for volume "cfg" : secret "my-secret" not found`, mountGraced},
		{"configmap not found is graced", `MountVolume.SetUp failed for volume "cfg" : configmap "my-cm" not found`, mountGraced},
		{"hostpath type check is immediate", `MountVolume.SetUp failed for volume "usb-device" : hostPath type check failed: /dev/ttyUSB0 is not a character device`, mountImmediate},
		{"subpath prepare is immediate", `failed to prepare subPath for volumeMount "data" of container "app"`, mountImmediate},
		{"subpath no such file is immediate", `MountVolume.SetUp failed for volume "data" : subPath "conf" not found: no such file or directory`, mountImmediate},
		{"attach timeout is transient", `Unable to attach or mount volumes: unmounted volumes=[data], timed out waiting for the condition`, mountNone},
		{"multi-attach is transient", `Multi-Attach error for volume "pvc-x" Volume is already exclusively attached to one node`, mountNone},
		{"unrelated", `Successfully pulled image`, mountNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyMountFailure(tt.msg); got != tt.want {
				t.Fatalf("classifyMountFailure(%q) = %v, want %v", tt.msg, got, tt.want)
			}
		})
	}
}

func TestScanPermanentMountFailure(t *testing.T) {
	now := time.Now()
	mkEvent := func(reason, msg string, age time.Duration) corev1.Event {
		return corev1.Event{
			InvolvedObject: corev1.ObjectReference{Name: "p"},
			Reason:         reason,
			Message:        msg,
			LastTimestamp:  metav1.NewTime(now.Add(-age)),
		}
	}

	t.Run("recent graced failure hits as graced", func(t *testing.T) {
		events := []corev1.Event{mkEvent("FailedMount", `secret "s" not found`, 10*time.Second)}
		_, kind, ok := scanPermanentMountFailure(events, now, DefaultMountEventRecency)
		if !ok || kind != mountGraced {
			t.Fatalf("expected graced hit, got kind=%v ok=%v", kind, ok)
		}
	})

	t.Run("immediate wins over graced", func(t *testing.T) {
		events := []corev1.Event{
			mkEvent("FailedMount", `secret "s" not found`, 5*time.Second),
			mkEvent("FailedMount", `failed to prepare subPath for volumeMount "data"`, 5*time.Second),
		}
		_, kind, ok := scanPermanentMountFailure(events, now, DefaultMountEventRecency)
		if !ok || kind != mountImmediate {
			t.Fatalf("expected immediate to win, got kind=%v ok=%v", kind, ok)
		}
	})

	t.Run("stale event ignored", func(t *testing.T) {
		events := []corev1.Event{mkEvent("FailedMount", `secret "s" not found`, 10*time.Minute)}
		if _, _, ok := scanPermanentMountFailure(events, now, DefaultMountEventRecency); ok {
			t.Fatal("expected stale FailedMount to be ignored")
		}
	})

	t.Run("transient reason ignored", func(t *testing.T) {
		events := []corev1.Event{mkEvent("FailedMount", `timed out waiting for the condition`, 5*time.Second)}
		if _, _, ok := scanPermanentMountFailure(events, now, DefaultMountEventRecency); ok {
			t.Fatal("expected transient FailedMount to be ignored")
		}
	})

	t.Run("non FailedMount reason ignored", func(t *testing.T) {
		events := []corev1.Event{mkEvent("FailedScheduling", `secret "s" not found`, 5*time.Second)}
		if _, _, ok := scanPermanentMountFailure(events, now, DefaultMountEventRecency); ok {
			t.Fatal("expected non-FailedMount reason to be ignored")
		}
	})

	t.Run("eventTime fallback when lastTimestamp zero", func(t *testing.T) {
		e := corev1.Event{
			InvolvedObject: corev1.ObjectReference{Name: "p"},
			Reason:         "FailedMount",
			Message:        `configmap "c" not found`,
			EventTime:      metav1.NewMicroTime(now.Add(-5 * time.Second)),
		}
		if _, _, ok := scanPermanentMountFailure([]corev1.Event{e}, now, DefaultMountEventRecency); !ok {
			t.Fatal("expected eventTime fallback to be honored")
		}
	})
}

func TestGraceTracker(t *testing.T) {
	t.Run("immediate signal is fatal at once", func(t *testing.T) {
		var g GraceTracker
		_, fatal, started := g.Observe(Signal{Reason: ReasonPermanentMount, Grace: 0}, true)
		if !fatal || started {
			t.Fatalf("immediate: fatal=%v started=%v, want true/false", fatal, started)
		}
	})

	t.Run("graced signal waits then fires", func(t *testing.T) {
		var g GraceTracker
		sig := Signal{Reason: ReasonImagePull, Grace: 10 * time.Millisecond}
		if _, fatal, started := g.Observe(sig, true); fatal || !started {
			t.Fatalf("first tick: fatal=%v started=%v, want false/true", fatal, started)
		}
		time.Sleep(20 * time.Millisecond)
		if _, fatal, _ := g.Observe(sig, true); !fatal {
			t.Fatal("expected fatal after grace elapsed")
		}
	})

	t.Run("healthy tick resets the window", func(t *testing.T) {
		var g GraceTracker
		sig := Signal{Reason: ReasonImagePull, Grace: time.Hour}
		g.Observe(sig, true)
		if _, _, started := g.Observe(Signal{}, false); started {
			t.Fatal("reset tick should not report started")
		}
		if _, _, started := g.Observe(sig, true); !started {
			t.Fatal("expected a fresh window after reset")
		}
	})

	t.Run("changed reason restarts the window", func(t *testing.T) {
		var g GraceTracker
		g.Observe(Signal{Reason: ReasonImagePull, Grace: time.Hour}, true)
		_, fatal, started := g.Observe(Signal{Reason: ReasonCrashLoop, Grace: time.Hour}, true)
		if fatal || !started {
			t.Fatalf("reason change: fatal=%v started=%v, want false/true", fatal, started)
		}
	})
}

func TestSchedulingGraceForMemoryPressureTaint(t *testing.T) {
	const taint = "1 node(s) had untolerated taint {node.kubernetes.io/memory-pressure: }"
	for _, tc := range []struct {
		message      string
		normal, want time.Duration
	}{
		{taint + ", 2 node(s) didn't match Pod's node affinity/selector", 5 * time.Minute, 6 * time.Minute},
		{taint, 10 * time.Minute, 10 * time.Minute},
		{"1 node(s) had untolerated taint {node.kubernetes.io/disk-pressure: }", 3 * time.Minute, 3 * time.Minute},
		{"1 Insufficient memory", time.Minute, time.Minute},
	} {
		pod := corev1.Pod{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{
			{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable, Message: tc.message},
		}}}
		if grace := SchedulingGrace(UnschedulableCondition(&pod), tc.normal); grace != tc.want {
			t.Errorf("message %q: grace %s, want %s", tc.message, grace, tc.want)
		}
	}
}
