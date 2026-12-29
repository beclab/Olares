package app

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/nodememory"
	"github.com/beclab/Olares/framework/app-service/pkg/prometheus"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

const testGi int64 = 1 << 30

func TestAdmissionReusesPodRequestAvailabilityForOneOperation(t *testing.T) {
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/nodes":
			io.WriteString(w, `{"kind":"NodeList","apiVersion":"v1","items":[{"metadata":{"name":"second","labels":{"kubernetes.io/os":"linux"}},"status":{"allocatable":{"memory":"1Gi"},"conditions":[{"type":"Ready","status":"True"}]}},{"metadata":{"name":"worker","labels":{"kubernetes.io/os":"linux"}},"status":{"allocatable":{"memory":"2Gi"},"conditions":[{"type":"Ready","status":"True"}]}}]}`)
		case "/api/v1/pods":
			reads.Add(1)
			io.WriteString(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sample := NewAdmissionSampler(&rest.Config{Host: server.URL})
	for operation := 1; operation <= 2; operation++ {
		ctx := sample(context.Background())
		for range 2 {
			got, err := GetSchedulableRequestAvailability(ctx)
			if err != nil || got.MemoryByNode["worker"] != 2*testGi {
				t.Fatalf("request availability = %+v, err = %v", got, err)
			}
		}
		if count := reads.Load(); int(count) != operation {
			t.Fatalf("after %d operations, read bound Pods %d times", operation, count)
		}
	}
}

func TestClusterAvailableResourceAccountsForInitPeakAndPodOverhead(t *testing.T) {
	requests := func(memory string) corev1.ResourceRequirements {
		return corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse(memory)}}
	}
	always := corev1.ContainerRestartPolicyAlways
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "worker", Labels: map[string]string{corev1.LabelOSStable: "linux"}},
		Status: corev1.NodeStatus{
			Allocatable: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")},
			Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "workload", Namespace: "default"},
		Spec: corev1.PodSpec{
			NodeName: node.Name,
			InitContainers: []corev1.Container{
				{Name: "sidecar", RestartPolicy: &always, Resources: requests("64Mi")},
				{Name: "setup", Resources: requests("1Gi")},
			},
			Containers: []corev1.Container{{Name: "app", Resources: requests("256Mi")}},
			Overhead:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("32Mi")},
		},
	}
	available, err := clusterAvailableResource(context.Background(), fake.NewSimpleClientset(node, pod))
	if err != nil {
		t.Fatal(err)
	}
	// 2048 - max(64 + 1024, 64 + 256) - 32 = 928 MiB.
	if available.Memory.Cmp(resource.MustParse("928Mi")) != 0 || available.MemoryByNode[node.Name] != 928<<20 {
		t.Fatalf("available memory = %s, by node = %v, want 928Mi", &available.Memory, available.MemoryByNode)
	}
}

func TestEvaluatePhysicalCapacity(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		CPU:    prometheus.Value{Total: 2},
		Memory: prometheus.Value{Total: 4 * float64(testGi)},
		Disk:   prometheus.Value{Total: 10 * float64(testGi)},
	}
	pressure, err := EvaluatePhysicalCapacity(ResourceState{CPU: 2001}, metrics, AllResourceDimensions)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(pressure) != 1 || pressure[0].Resource != "cpu" || !pressure[0].Pressured {
		t.Fatalf("unexpected pressure: %#v", pressure)
	}
}

func TestEvaluateClusterPressureUsesThresholdAndDiskReserve(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		MemoryAdmissionReserve: new(nodememory.AdmissionReserve),
		CPU:                    prometheus.Value{Total: 10, Usage: 8},
		Memory:                 prometheus.Value{Total: 10 * float64(testGi), Usage: 6 * float64(testGi)},
		Disk:                   prometheus.Value{Total: 100 * float64(testGi), Usage: 86 * float64(testGi)},
	}
	pressure, err := EvaluateClusterPressure(ResourceState{CPU: 1001}, metrics, AllResourceDimensions)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(pressure) != 2 || pressure[0].Resource != "disk" || pressure[1].Resource != "cpu" {
		t.Fatalf("unexpected pressure: %#v", pressure)
	}
}

func TestEvaluateOwnerPressureTreatsZeroTotalsAsUnlimited(t *testing.T) {
	pressure, err := EvaluateOwnerPressure(ResourceState{CPU: 1000, Memory: testGi}, &prometheus.ClusterMetrics{}, AllResourceDimensions)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(pressure) != 0 {
		t.Fatalf("zero owner quota should be unlimited: %#v", pressure)
	}
}

func TestEvaluateClusterPressureBlocksExistingOveruse(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		MemoryAdmissionReserve: new(nodememory.AdmissionReserve),
		CPU:                    prometheus.Value{Total: 10, Usage: 10},
		Memory:                 prometheus.Value{Total: 10 * float64(testGi)},
		Disk:                   prometheus.Value{Total: 100 * float64(testGi)},
	}
	pressure, err := EvaluateClusterPressure(ResourceState{}, metrics, AllResourceDimensions)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(pressure) != 1 || pressure[0].Resource != "cpu" {
		t.Fatalf("existing overuse must remain pressure: %#v", pressure)
	}
}

func TestEvaluateK8sRequestUsesStrictComparison(t *testing.T) {
	cpu := resource.MustParse("1000m")
	memory := resource.MustParse("1Gi")
	pressure, err := EvaluateK8sRequest(ResourceState{CPU: 1000, Memory: testGi}, AllResourceDimensions, cpu, memory)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(pressure) != 2 || pressure[0].Resource != "cpu" || pressure[1].Resource != "memory" {
		t.Fatalf("equal availability must fail: %#v", pressure)
	}
}

func TestResourceEvaluatorsRejectInvalidMetrics(t *testing.T) {
	if _, err := EvaluateClusterPressure(ResourceState{}, nil, AllResourceDimensions); err == nil {
		t.Fatal("nil metrics must fail")
	}
	metrics := &prometheus.ClusterMetrics{
		CPU:    prometheus.Value{Total: 1},
		Memory: prometheus.Value{Total: 1},
		Disk:   prometheus.Value{Total: 1, Usage: -1},
	}
	if _, err := EvaluateClusterPressure(ResourceState{}, metrics, AllResourceDimensions); err == nil {
		t.Fatal("negative usage must fail")
	}
}

func TestMetricErrorsIdentifyResource(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		CPU:    prometheus.Value{Total: 0},
		Memory: prometheus.Value{Total: 10 * float64(testGi)},
		Disk:   prometheus.Value{Total: 100 * float64(testGi)},
	}
	_, err := EvaluatePhysicalCapacity(ResourceState{CPU: 1}, metrics, ResourceDimensions{CPU: true})
	var metricErr *MetricsUnavailableError
	if !errors.As(err, &metricErr) || metricErr.Resource != constants.CPU {
		t.Fatalf("physical capacity error=%v, want cpu MetricsUnavailableError", err)
	}

	metrics.CPU.Total = 10
	metrics.CPU.Usage = math.NaN()
	_, err = EvaluateClusterPressure(ResourceState{}, metrics, ResourceDimensions{CPU: true})
	if !errors.As(err, &metricErr) || metricErr.Resource != constants.CPU {
		t.Fatalf("cluster pressure error=%v, want cpu MetricsUnavailableError", err)
	}
}

func TestMetricRequirementFailureUsesStructuredFriendlyResponse(t *testing.T) {
	resourceType, reason, err, ok := metricRequirementFailure(
		&MetricsUnavailableError{Resource: constants.Memory, Detail: "usage"},
		v1alpha1.InstallOp,
	)
	if !ok {
		t.Fatal("metric error should be recognized")
	}
	if resourceType != constants.Memory || reason != constants.MetricsUnavailable {
		t.Fatalf("resource=%q reason=%q", resourceType, reason)
	}
	if got, want := err.Error(), "Resource metrics are temporarily unavailable. Unable to install the application. Please try again later."; got != want {
		t.Fatalf("message=%q, want %q", got, want)
	}
}

func TestResourceDimensionsPreserveOptionalRequirementSemantics(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		CPU:    prometheus.Value{Total: 10, Usage: 10},
		Memory: prometheus.Value{Total: 10 * float64(testGi), Usage: 10 * float64(testGi)},
		Disk:   prometheus.Value{Total: 100 * float64(testGi)},
	}
	pressure, err := EvaluateClusterPressure(ResourceState{}, metrics, ResourceDimensions{})
	if err != nil {
		t.Fatalf("cluster pressure: %v", err)
	}
	if len(pressure) != 0 {
		t.Fatalf("absent cpu and memory requirements must be skipped: %#v", pressure)
	}

	pressure, err = EvaluateOwnerPressure(ResourceState{}, metrics, ResourceDimensions{})
	if err != nil {
		t.Fatalf("owner pressure: %v", err)
	}
	if len(pressure) != 0 {
		t.Fatalf("absent owner requirements must be skipped: %#v", pressure)
	}
}

func TestClusterDiskReserveDoesNotRequireDiskPresence(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		CPU:    prometheus.Value{Total: 10},
		Memory: prometheus.Value{Total: 10 * float64(testGi)},
		Disk:   prometheus.Value{Total: 100 * float64(testGi), Usage: 86 * float64(testGi)},
	}
	pressure, err := EvaluateClusterPressure(ResourceState{}, metrics, ResourceDimensions{})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(pressure) != 1 || pressure[0].Resource != "disk" {
		t.Fatalf("disk reserve must always apply: %#v", pressure)
	}
}

func TestClusterPressureSkipsAbsentDiskRequirement(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		CPU:    prometheus.Value{Total: 10},
		Memory: prometheus.Value{Total: 10 * float64(testGi)},
		Disk:   prometheus.Value{Total: 100 * float64(testGi)},
	}
	pressure, err := EvaluateClusterPressure(ResourceState{Disk: 100 * testGi}, metrics, ResourceDimensions{})
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(pressure) != 0 {
		t.Fatalf("absent disk requirement must be skipped while reserve still applies: %#v", pressure)
	}
}

func TestClusterPressureChecksPresentDiskRequirement(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		Disk: prometheus.Value{Total: 100 * float64(testGi), Usage: 40 * float64(testGi)},
	}
	pressure, err := EvaluateClusterPressure(
		ResourceState{Disk: 51 * testGi},
		metrics,
		ResourceDimensions{Disk: true},
	)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(pressure) != 1 || pressure[0].Resource != "disk" {
		t.Fatalf("present disk requirement must respect headroom: %#v", pressure)
	}
}

func TestEvaluatePhysicalCapacityIgnoresUsage(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		CPU:    prometheus.Value{Total: 2, Usage: -1},
		Memory: prometheus.Value{Total: 4 * float64(testGi)},
		Disk:   prometheus.Value{Total: 10 * float64(testGi)},
	}
	if _, err := EvaluatePhysicalCapacity(ResourceState{CPU: 1}, metrics, ResourceDimensions{CPU: true}); err != nil {
		t.Fatalf("usage must not affect physical capacity: %v", err)
	}
	metrics.CPU.Total = 0
	if _, err := EvaluatePhysicalCapacity(ResourceState{CPU: 1}, metrics, ResourceDimensions{CPU: true}); err == nil {
		t.Fatal("selected total must fail closed")
	}
}

func TestEvaluateK8sRequestDistinguishesAbsentAndExplicitZero(t *testing.T) {
	zero := resource.MustParse("0")
	if pressure, err := EvaluateK8sRequest(ResourceState{}, ResourceDimensions{}, zero, zero); err != nil || len(pressure) != 0 {
		t.Fatalf("absent requirements must be skipped: pressure=%#v err=%v", pressure, err)
	}
	pressure, err := EvaluateK8sRequest(ResourceState{}, ResourceDimensions{CPU: true, Memory: true}, zero, zero)
	if err != nil {
		t.Fatalf("explicit zero: %v", err)
	}
	if len(pressure) != 2 {
		t.Fatalf("explicit zero still requires positive availability: %#v", pressure)
	}
}

func TestResumeClusterMemoryUsesLiveSampleOnlyWhenRequired(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.FormValue("query")
		if strings.Contains(query, "memory") || query == "" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected resume query %q", query)
		}
		w.Header().Set("Content-Type", "application/json")
		value := "107374182400"
		if strings.Contains(query, "node_filesystem_avail_bytes") || strings.Contains(query, "node_cpu_utilisation") {
			value = "1"
		}
		io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1,"`+value+`"]}]}}`)
	}))
	defer server.Close()
	old := clusterMetricsEndpoint
	clusterMetricsEndpoint = server.URL
	t.Cleanup(func() { clusterMetricsEndpoint = old })
	cfg := &appcfg.ApplicationConfig{}
	ctx := nodememory.WithSample(t.Context(), func(context.Context) (nodememory.Snapshot, error) {
		t.Fatal("unexpected sample for an app without a memory requirement")
		return nil, nil
	})
	if _, _, err := CheckAppRequirementWithContext(ctx, cfg, v1alpha1.ResumeOp); err != nil {
		t.Fatal(err)
	}
	request := resource.MustParse("2Gi")
	cfg.Requirement.Memory = &request
	for _, tc := range []struct {
		available int64
		blocked   bool
	}{{2*testGi + nodememory.AdmissionReserve - 1, true}, {2*testGi + nodememory.AdmissionReserve, false}} {
		ctx := nodememory.WithSample(t.Context(), func(context.Context) (nodememory.Snapshot, error) {
			return nodememory.Snapshot{"node": {Total: 10 * testGi, Available: tc.available}}, nil
		})
		_, reason, err := CheckAppRequirementWithContext(ctx, cfg, v1alpha1.ResumeOp)
		if (err != nil) != tc.blocked || (tc.blocked && reason != constants.SystemMemoryPressure) {
			t.Errorf("available=%d: reason=%v err=%v", tc.available, reason, err)
		}
	}
}

func TestMemoryRequestAvailabilityPreservesCPUAccounting(t *testing.T) {
	node := func(name string) *corev1.Node {
		return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{corev1.LabelOSStable: "linux"}}, Status: corev1.NodeStatus{
			Allocatable: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("6Gi"), corev1.ResourceCPU: resource.MustParse("2")},
			Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
		}}
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "existing", Namespace: "default"}, Spec: corev1.PodSpec{NodeName: "a", Containers: []corev1.Container{
		{Name: "main", Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("8Gi"), corev1.ResourceCPU: resource.MustParse("3")}}},
	}}}
	edge := node("edge")
	edge.Labels["node-role.kubernetes.io/edge"] = ""
	windows := node("windows")
	windows.Labels[corev1.LabelOSStable] = "windows"
	cordoned := node("cordoned")
	cordoned.Spec.Unschedulable = true
	notReady := node("not-ready")
	notReady.Status.Conditions[0].Status = corev1.ConditionFalse
	pod.Spec.InitContainers = []corev1.Container{{Name: "setup", Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("6")}}}}
	pod.Spec.Overhead = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}
	got, err := clusterAvailableResource(t.Context(), fake.NewSimpleClientset(node("a"), node("b"), edge, windows, cordoned, notReady, pod))
	// Four Ready, uncordoned nodes contribute 8 CPU minus 3 regular-container CPU.
	// The overcommitted Linux node contributes zero memory; only node b has 6 GiB left.
	if err != nil || len(got.Nodes) != 2 || got.MemoryByNode["a"] != 0 || got.Memory.Cmp(resource.MustParse("6Gi")) != 0 || got.CPU.Cmp(resource.MustParse("5")) != 0 {
		t.Fatalf("availability=%v err=%v", got, err)
	}
}

func TestAdmissionRequiresPerNodeReserveEvenWhenItIsZero(t *testing.T) {
	metrics := &prometheus.ClusterMetrics{
		Memory: prometheus.Value{Total: 10 * float64(testGi), Usage: 10 * float64(testGi)},
		Disk:   prometheus.Value{Total: 100 * float64(testGi)},
	}
	if _, err := EvaluateClusterPressure(ResourceState{Memory: 1}, metrics, ResourceDimensions{Memory: true}); err == nil {
		t.Fatal("admission used historical memory without a live sample")
	}
	metrics.MemoryAdmissionReserve = new(int64)
	pressure, err := EvaluateClusterPressure(ResourceState{Memory: 1}, metrics, ResourceDimensions{Memory: true})
	if err != nil || len(pressure) != 1 || pressure[0].Available != 0 || pressure[0].Capacity != 10*testGi {
		t.Fatalf("zero reserve from fully used nodes = %+v, err = %v", pressure, err)
	}
	req := resource.MustParse("1Gi")
	cfg := &appcfg.ApplicationConfig{}
	cfg.Requirement.Memory = &req
	if _, _, err := CheckAppRequirementWithContext(t.Context(), cfg, v1alpha1.ResumeOp); err == nil || !strings.Contains(err.Error(), "missing live memory sample") {
		t.Fatalf("missing sample at admission entry point: %v", err)
	}
}
