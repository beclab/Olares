package appinstaller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/client/clientset"
	"github.com/beclab/Olares/framework/app-service/pkg/errcode"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	kubetesting "k8s.io/client-go/testing"
)

type fakeKubeClient struct{ k kubernetes.Interface }

func (f fakeKubeClient) Kubernetes() kubernetes.Interface { return f.k }
func (f fakeKubeClient) Config() *rest.Config             { return &rest.Config{} }

func startupOps(objs ...runtime.Object) *HelmOps {
	return &HelmOps{
		ctx:    context.Background(),
		app:    &appcfg.ApplicationConfig{AppName: "demo", Namespace: "demo-alice"},
		client: &clientset.ClientSet{KubeClient: fakeKubeClient{kubefake.NewSimpleClientset(objs...)}},
	}
}

func int32p(v int32) *int32 { return &v }

func deploy(gen, observed int64, replicas, updated int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "demo", Namespace: "demo-alice", Generation: gen},
		Spec:       appsv1.DeploymentSpec{Replicas: int32p(replicas)},
		Status:     appsv1.DeploymentStatus{ObservedGeneration: observed, UpdatedReplicas: updated},
	}
}

func startedPod(name string, terminating bool) *corev1.Pod {
	started := true
	p := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "demo-alice", CreationTimestamp: metav1.NewTime(time.Now().Add(-time.Minute))},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c"}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{Name: "c", Started: &started}}},
	}
	if terminating {
		now := metav1.Now()
		p.DeletionTimestamp = &now
		p.Finalizers = []string{"test/keep"}
	}
	return p
}

// The device case: a Recreate update right after helm applied new
// values. The Deployment saw the new spec but has no pod on it yet; the
// only pod listed is the old one, terminating with its container still
// marked started. That is not "started".
func TestIsStartUp_OldTerminatingPodDuringRecreate(t *testing.T) {
	h := startupOps(deploy(2, 2, 1, 0), startedPod("demo-old", true))
	ok, _ := h.isStartUp()
	if ok {
		t.Fatal("isStartUp = true before the new pod exists")
	}
}

// helm has written the new spec but the Deployment controller has not
// observed it: the old, fully started pod must not count.
func TestIsStartUp_SpecNotObservedYet(t *testing.T) {
	h := startupOps(deploy(3, 2, 1, 1), startedPod("demo-old", false))
	ok, _ := h.isStartUp()
	if ok {
		t.Fatal("isStartUp = true before the Deployment observed the new spec")
	}
}

// Rolled out and the new pod started: started.
func TestIsStartUp_RolledOutAndStarted(t *testing.T) {
	h := startupOps(deploy(2, 2, 1, 1), startedPod("demo-new", false), startedPod("demo-old", true))
	ok, err := h.isStartUp()
	if !ok || err != nil {
		t.Fatalf("isStartUp = %v, %v; want true", ok, err)
	}
}

func TestStartupLooksUpEventsForCurrentPodUID(t *testing.T) {
	pod := startedPod("vllm-1", false)
	pod.UID = "replacement-uid"
	h := startupOps()
	if _, err := h.checkIfStartup([]corev1.Pod{*pod}, false); err != nil {
		t.Fatal(err)
	}
	actions := h.client.KubeClient.Kubernetes().(*kubefake.Clientset).Actions()
	if len(actions) != 1 || !actions[0].Matches("list", "events") {
		t.Fatalf("expected one event list, got %v", actions)
	}
	list := actions[0].(kubetesting.ListAction)
	uid, ok := list.GetListRestrictions().Fields.RequiresExactMatch("involvedObject.uid")
	if list.GetNamespace() != pod.Namespace || !ok || uid != string(pod.UID) {
		t.Fatalf("event query used namespace %q, selector %q", list.GetNamespace(), list.GetListRestrictions().Fields)
	}
}

func TestRolledOut(t *testing.T) {
	onDelete := appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Generation: 2},
		Spec: appsv1.StatefulSetSpec{Replicas: int32p(2),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType}},
		Status: appsv1.StatefulSetStatus{ObservedGeneration: 2, UpdatedReplicas: 0},
	}
	rolling := appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Generation: 2},
		Spec:       appsv1.StatefulSetSpec{Replicas: int32p(2)},
		Status:     appsv1.StatefulSetStatus{ObservedGeneration: 2, UpdatedReplicas: 1},
	}
	cases := []struct {
		name string
		deps []appsv1.Deployment
		stss []appsv1.StatefulSet
		want bool
	}{
		{"nothing", nil, nil, true},
		{"deploy rolled out", []appsv1.Deployment{*deploy(2, 2, 1, 1)}, nil, true},
		{"deploy not observed", []appsv1.Deployment{*deploy(3, 2, 1, 1)}, nil, false},
		{"deploy partially updated", []appsv1.Deployment{*deploy(2, 2, 2, 1)}, nil, false},
		{"deploy scaled to zero", []appsv1.Deployment{*deploy(3, 2, 0, 0)}, nil, true},
		{"sts OnDelete does not need updated replicas", nil, []appsv1.StatefulSet{onDelete}, true},
		{"sts rolling partially updated", nil, []appsv1.StatefulSet{rolling}, false},
	}
	for _, tc := range cases {
		if got := rolledOut(tc.deps, tc.stss); got != tc.want {
			t.Errorf("%s: rolledOut = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A scheduled pod Pending past a minute because its image cannot be
// pulled says so, instead of a bare "pod is pending".
func TestStartupPendingErr_NamesWaitingContainer(t *testing.T) {
	created := time.Now().Add(-2 * time.Minute)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "demo", CreationTimestamp: metav1.NewTime(created)},
		Status: corev1.PodStatus{
			Phase:      corev1.PodPending,
			Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionTrue, LastTransitionTime: metav1.NewTime(created)}},
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "proxy", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
				{Name: "web", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
					Reason: "ImagePullBackOff", Message: `Back-off pulling image "x/y:z"`}}},
			},
		},
	}
	err := startupPendingErr(pod, 2*time.Minute, false)
	if !errors.Is(err, errcode.ErrPodPending) {
		t.Fatalf("err = %v, want ErrPodPending", err)
	}
	if !strings.Contains(err.Error(), "container web: ImagePullBackOff") {
		t.Fatalf("err = %q, want the waiting container named", err)
	}
}
