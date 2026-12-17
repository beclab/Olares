package validation

import (
	"context"
	"encoding/json"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/nodememory"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/manifest"
	promapi "github.com/prometheus/client_golang/api"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestSubmissionMemoryUsesPerNodeHeadroomAndUpgradeDelta(t *testing.T) {
	const gib = int64(1 << 30)
	reads := 0
	ctx := nodememory.WithSample(t.Context(), func(context.Context) (nodememory.Snapshot, error) {
		reads++
		return nodememory.Snapshot{
			"below-reserve": {Total: 8 * gib, Available: gib},
			"has-space":     {Total: 16 * gib, Available: nodememory.AdmissionReserve + 2*gib},
		}, nil
	})
	for _, tc := range []struct {
		op       v1alpha1.OpType
		prev     v1alpha1.ApplicationManagerState
		required int64
		wantOK   bool
	}{
		{v1alpha1.InstallOp, "", 2 * gib, true},
		{v1alpha1.InstallOp, "", 2*gib + 1, false},
		{v1alpha1.UpgradeOp, v1alpha1.Running, 3 * gib, true},
		{v1alpha1.UpgradeOp, v1alpha1.Running, 3*gib + 1, false},
		{v1alpha1.UpgradeOp, v1alpha1.Stopped, 12 * gib, true},
	} {
		d, err := CheckMemoryHeadroom(ctx, Input{Op: tc.op, PrevState: tc.prev, AppConfig: appWithLegacyReq(0, tc.required, 0), PrevAppConfig: appWithLegacyReq(0, gib, 0)})
		if err != nil || d.OK != tc.wantOK {
			t.Errorf("%+v: decision=%+v err=%v", tc, d, err)
		}
	}
	if reads != 1 {
		t.Fatalf("sample read %d times", reads)
	}
}

func TestIndivisiblePodRequiresBothBalancesOnSameEligibleNode(t *testing.T) {
	const gib int64 = 1 << 30
	capacity := &apputils.RequestAvailability{MemoryByNode: map[string]int64{"a": 6 * gib, "b": 6 * gib, "c": 6 * gib}}
	sample := nodememory.Snapshot{}
	for _, name := range []string{"a", "b", "c"} {
		capacity.Nodes = append(capacity.Nodes, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"zone": name}}})
		sample[name] = nodememory.Memory{Total: 16 * gib, Available: nodememory.AdmissionReserve + 2*gib}
	}
	pod := &corev1.Pod{}
	check := func(required int64, want bool) {
		t.Helper()
		names, err := memoryCandidates(&pod.Spec, nil, capacity, sample)
		remaining := map[string]int64{}
		for _, n := range names {
			remaining[n] = min(nodememory.Headroom(sample[n].Available), capacity.MemoryByNode[n])
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := podMemoryFits([]podMemoryDemand{{nodes: names, count: 1, size: required * gib}}, remaining, 0)
		if err != nil || got != want {
			t.Fatalf("want %t for %d GiB, got %t (%v)", want, required, got, err)
		}
	}
	check(5, false)
	check(2, true)
	sample["b"] = nodememory.Memory{Total: 16 * gib, Available: nodememory.AdmissionReserve + 6*gib}
	capacity.MemoryByNode["b"] = 2 * gib
	check(5, false)
	capacity.MemoryByNode["b"] = 5 * gib
	check(5, true)
	pod.Spec.NodeSelector = map[string]string{"zone": "a"}
	check(5, false)
	pod.Spec.NodeSelector["zone"] = "b"
	check(5, true)
}

func TestPendingPodTemplatesCheckOnlyTheWorkloadsBeingStarted(t *testing.T) {
	cfg := &appcfg.ApplicationConfig{AppName: "viewer", Namespace: "viewer-alice", OwnerName: "alice"}
	makeDep := func(name, release string, count int32) *appsv1.Deployment {
		return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cfg.Namespace, Annotations: map[string]string{"meta.helm.sh/release-name": release}},
			Spec: appsv1.DeploymentSpec{Replicas: &count, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: name}}}}}}
	}
	defaultDeployment := makeDep("default", "viewer", 1)
	defaultDeployment.Spec.Replicas = nil
	makeSet := func(name string, count *int32) *appsv1.StatefulSet {
		return &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cfg.Namespace},
			Spec: appsv1.StatefulSetSpec{Replicas: count, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: name}}}}}}
	}
	c := testutil.NewFakeClient(makeDep("pending", "viewer", 0), makeDep("running", "viewer", 1), makeDep("other", "other-release", 0),
		defaultDeployment, makeSet("pending-set", new(int32)), makeSet("default-set", nil))
	templates, err := PendingPodTemplates(t.Context(), c, cfg, false)
	if err != nil || len(templates) != 2 || templates[0].Spec.Containers[0].Name != "pending" || templates[1].Spec.Containers[0].Name != "pending-set" {
		t.Fatalf("templates=%v err=%v", templates, err)
	}
}

func TestNodePressureKeepsDeclaredMemoryWithoutPodRequests(t *testing.T) {
	previous := promapi.DefaultRoundTripper
	t.Cleanup(func() { promapi.DefaultRoundTripper = previous })
	promapi.DefaultRoundTripper = emptyNodeMetrics{}
	cfg := appWithLegacyReq(0, 2<<30, 0)
	cfg.AppName, cfg.Namespace = "viewer", "viewer-alice"
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker"}}
	node.Labels = map[string]string{corev1.LabelOSStable: "linux"}
	node.Status.Allocatable = corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("8Gi")}
	node.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}
	base := requestContext(t, corev1.NodeList{TypeMeta: metav1.TypeMeta{Kind: "NodeList", APIVersion: "v1"}, Items: []corev1.Node{*node}})
	meta := metav1.ObjectMeta{Name: cfg.AppName, Namespace: cfg.Namespace}
	for _, workload := range []client.Object{
		&batchv1.Job{ObjectMeta: meta},
		&appsv1.Deployment{ObjectMeta: meta, Spec: appsv1.DeploymentSpec{Replicas: new(int32)}},
	} {
		c := testutil.NewFakeClient(node, workload)
		for _, avail := range []int64{1 << 30, 2 << 30} {
			ctx := nodememory.WithSample(base, func(context.Context) (nodememory.Snapshot, error) {
				return nodememory.Snapshot{"worker": {Total: 16 << 30, Available: nodememory.AdmissionReserve + avail}}, nil
			})
			d, err := (nodePressureValidator{}).Validate(ctx, Input{Client: c, AppConfig: cfg, Op: v1alpha1.InstallOp})
			if err != nil || d.OK != (avail >= 2<<30) || (!d.OK && d.Reason != constants.NodePressure) {
				t.Fatalf("%T with %d headroom: decision=%+v err=%v", workload, avail, d, err)
			}
		}
	}
}

type emptyNodeMetrics struct{}

func (emptyNodeMetrics) RoundTrip(*http.Request) (*http.Response, error) {
	body := `{"status":"success","data":{"resultType":"vector","result":[]}}`
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestPreHelmPodTemplatesAllowDistributedInstall(t *testing.T) {
	previous := promapi.DefaultRoundTripper
	t.Cleanup(func() { promapi.DefaultRoundTripper = previous })
	promapi.DefaultRoundTripper = emptyNodeMetrics{}
	nodes := corev1.NodeList{TypeMeta: metav1.TypeMeta{Kind: "NodeList", APIVersion: "v1"}}
	sample := nodememory.Snapshot{}
	for _, name := range []string{"a", "b"} {
		nodes.Items = append(nodes.Items, corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{corev1.LabelOSStable: "linux"}},
			Status: corev1.NodeStatus{
				Allocatable: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")},
				Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		})
		sample[name] = nodememory.Memory{Total: 8 << 30, Available: nodememory.AdmissionReserve + 2<<30}
	}
	ctx := requestContext(t, nodes)
	ctx = nodememory.WithSample(ctx, func(context.Context) (nodememory.Snapshot, error) { return sample, nil })
	cfg := appWithLegacyReq(0, 4<<30, 0)
	cfg.Namespace = "viewer-alice"
	validator := nodePressureValidator{}
	c := testutil.NewFakeClient(&nodes.Items[0], &nodes.Items[1])
	pod := func(memory string) utils.WorkloadPodTemplate {
		return utils.WorkloadPodTemplate{Replicas: 1, PodTemplateSpec: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(memory)},
		}}}}}}
	}
	pin := func(t utils.WorkloadPodTemplate, count int32) utils.WorkloadPodTemplate {
		t.Spec.NodeName = "a"
		t.Replicas = count
		return t
	}
	limited := pod("2Gi")
	res := &limited.Spec.Containers[0].Resources
	res.Limits = res.Requests
	res.Requests = nil
	for _, tc := range []struct {
		templates []utils.WorkloadPodTemplate
		wantOK    bool
	}{
		{nil, false},
		{[]utils.WorkloadPodTemplate{pin(pod("2Gi"), 2)}, false},
		{[]utils.WorkloadPodTemplate{pin(pod("2Gi"), 1), pin(limited, 1)}, false},
		{[]utils.WorkloadPodTemplate{pin(pod("1Gi"), 1), pin(pod("0"), 1)}, false},
		{[]utils.WorkloadPodTemplate{pod("2Gi"), limited}, true},
		{[]utils.WorkloadPodTemplate{pod("2Gi"), pod("2Gi")}, true},
		{[]utils.WorkloadPodTemplate{pod("3Gi"), pod("1Gi")}, false},
	} {
		d, err := validator.Validate(ctx, Input{AppConfig: cfg, Client: c, Op: v1alpha1.InstallOp, PodTemplates: tc.templates})
		if err != nil || d.OK != tc.wantOK {
			t.Fatalf("templates=%v got %+v err=%v", tc.templates, d, err)
		}
	}
}

func requestContext(t *testing.T, nodes corev1.NodeList) context.Context {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/nodes":
			json.NewEncoder(w).Encode(nodes)
		case "/api/v1/pods":
			io.WriteString(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return apputils.NewAdmissionSampler(&rest.Config{Host: server.URL})(t.Context())
}

func TestMixedGPUWorkloadsKeepCPUConsumerAndOrdinaryPods(t *testing.T) {
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{}}
	for name, mode := range map[string]string{"worker": "nvidia", "frontend": "cpu"} {
		cfg.WorkloadOptions[name] = appcfg.WorkloadOption{Accelerator: &manifest.WorkloadAccelerator{Modes: []appcfg.ResourceMode{{Mode: mode, ResourceRequirement: appcfg.ResourceRequirement{RequiredMemory: "4Gi"}}}}}
	}
	var templates []utils.WorkloadPodTemplate
	for _, n := range []string{"worker", "frontend", "side"} {
		templates = append(templates, utils.WorkloadPodTemplate{Workload: metav1.ObjectMeta{Name: n}, Replicas: 1})
	}
	ordinary := UnboundPodTemplates(cfg, templates)
	if len(ordinary) != 2 || ordinary[0].Workload.Name != "frontend" || ordinary[1].Workload.Name != "side" {
		t.Fatal(ordinary)
	}
	if got := unboundDeclaredMemory(cfg); got != 4<<30 {
		t.Fatal(got)
	}
}
func TestSharedGPUResumeExcludesOldInjectedHostButKeepsClientConstraint(t *testing.T) {
	cfg := &appcfg.ApplicationConfig{AppName: "viewer", Namespace: "viewer-bob", OwnerName: "bob", APIVersion: appcfg.V2, SubCharts: []appcfg.Chart{{Name: "server", Shared: true}}}
	owner := *cfg
	owner.OwnerName = "alice"
	owner.SelectedGpuType = "nvidia"
	raw, err := json.Marshal(owner)
	if err != nil {
		t.Fatal(err)
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "server-shared", Labels: map[string]string{constants.ApplicationInstallUserLabel: "alice"}}}
	am := &v1alpha1.ApplicationManager{ObjectMeta: metav1.ObjectMeta{Name: "viewer-alice"}, Spec: v1alpha1.ApplicationManagerSpec{AppName: "viewer", AppOwner: "alice", Type: v1alpha1.App, Config: string(raw)}}
	workload := func(name, namespace string) *appsv1.Deployment {
		return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}, Spec: appsv1.DeploymentSpec{Replicas: new(int32), Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{NodeSelector: map[string]string{corev1.LabelHostname: "old"}}}}}
	}
	gpu := workload("server", "server-shared")
	gpu.Annotations = map[string]string{constants.ApplicationGPUInjectAnnotation: "true"}
	clientPod := workload("viewer", "viewer-bob")
	templates, err := PendingPodTemplates(t.Context(), testutil.NewFakeClient(ns, am, gpu, clientPod), cfg, true)
	if err != nil || len(templates) != 1 || templates[0].Workload.Name != "viewer" || templates[0].Spec.NodeSelector[corev1.LabelHostname] != "old" {
		t.Fatalf("templates=%+v err=%v", templates, err)
	}
}

func TestPodMemoryPacking(t *testing.T) {
	ab := []string{"a", "b"}
	cases := []struct {
		name     string
		capacity map[string]int64
		groups   []podMemoryDemand
		residual int64
		want     bool
	}{
		{"unrelated node cannot help", map[string]int64{"a": 5, "b": 5, "c": 10}, []podMemoryDemand{{ab, 5, 2, false}, {ab, 5, 2, false}}, 0, false},
		{"fragmented across three workloads", map[string]int64{"a": 5, "b": 5}, []podMemoryDemand{{ab, 3, 1, false}, {ab, 3, 1, false}, {ab, 3, 1, false}}, 0, false},
		{"residual fits", map[string]int64{"a": 5, "b": 5}, []podMemoryDemand{{ab, 3, 2, false}}, 2, true},
		{"residual cannot be split", map[string]int64{"a": 5, "b": 5}, []podMemoryDemand{{ab, 3, 2, false}}, 3, false},
		{"retry another distribution", map[string]int64{"a": 10, "b": 10}, []podMemoryDemand{{ab, 6, 1, false}, {ab, 5, 1, false}, {ab, 3, 1, false}, {ab, 2, 3, false}}, 0, true},
		{"many tiny replicas", map[string]int64{"a": 1 << 30, "b": 1 << 30}, []podMemoryDemand{{ab, 1, 1 << 31, false}}, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := podMemoryFits(tc.groups, tc.capacity, tc.residual)
			if err != nil || got != tc.want {
				t.Fatalf("fits = %v, err = %v, want %v", got, err, tc.want)
			}
		})
	}
}
