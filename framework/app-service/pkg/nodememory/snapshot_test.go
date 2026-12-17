package nodememory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestMemoryFormula(t *testing.T) {
	gauge := func(key, value string) string {
		name := "node_memory_" + key + "_bytes"
		return fmt.Sprintf("# TYPE %s gauge\n%s %s\n", name, name, value)
	}
	valid := gauge("MemTotal", "1e3") + gauge("MemFree", "40") + gauge("Cached", "100") +
		gauge("Buffers", "20") + gauge("SReclaimable", "5") + gauge("Shmem", "30") + gauge("MemAvailable", "90")
	m, err := parseMemory(strings.NewReader(valid))
	if err != nil || m != (Memory{1000, 135}) {
		t.Fatalf("got %+v, %v", m, err)
	}
	for _, bad := range []string{
		strings.ReplaceAll(valid, "node_memory_Buffers_bytes", "other"),
		strings.ReplaceAll(valid, "node_memory_Shmem_bytes", "other"),
		strings.ReplaceAll(valid, " 30\n", " 101\n"),
		strings.ReplaceAll(valid, " 100\n", " NaN\n"),
		strings.ReplaceAll(valid, " 100\n", " 1000\n"),
		valid + "node_memory_MemFree_bytes 40\n",
	} {
		if _, err := parseMemory(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted invalid memory series")
		}
	}
}

func TestRequestMemoryIsCompleteAndSampledOnce(t *testing.T) {
	node := func(name string, ready corev1.ConditionStatus) corev1.Node {
		return corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{corev1.LabelOSStable: "linux"}}, Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: ready}}}}
	}
	nodes := []corev1.Node{node("a", corev1.ConditionTrue), node("b", corev1.ConditionTrue), node("offline", corev1.ConditionFalse)}
	maintenance := node("cordoned", corev1.ConditionTrue)
	maintenance.Spec.Unschedulable = true
	nodes = append(nodes, maintenance)
	targets := map[string]string{"a": "exporter-a", "b": "exporter-b"}
	var reads atomic.Int32
	collect := func(ctx context.Context) (Snapshot, error) {
		return sampleNodes(ctx, nodes, targets, func(_ context.Context, pod string) (Memory, error) {
			reads.Add(1)
			if pod == "exporter-a" {
				return Memory{1000, 100}, nil
			}
			return Memory{2000, 400}, nil
		})
	}
	ctx := WithSample(t.Context(), collect)
	cluster, err := FromContext(ctx)
	if err != nil || cluster.Cluster() != (Memory{3000, 500}) {
		t.Fatalf("cluster: %v %v", cluster, err)
	}
	binding, err := FromContext(ctx)
	if err != nil || binding["b"] != (Memory{2000, 400}) || reads.Load() != 2 {
		t.Fatalf("binding: %v reads=%d %v", binding, reads.Load(), err)
	}
	if _, err = FromContext(WithSample(t.Context(), collect)); err != nil || reads.Load() != 4 {
		t.Fatal("a new request must resample")
	}
	delete(targets, "b")
	if partial, err := FromContext(WithSample(t.Context(), collect)); err == nil || partial != nil {
		t.Fatalf("partial snapshot: %v %v", partial, err)
	}
}

func TestRequestMemoryReusesFailure(t *testing.T) {
	want := errors.New("exporter unavailable")
	count := 0
	ctx := WithSample(t.Context(), func(context.Context) (Snapshot, error) { count++; return nil, want })
	for range 2 {
		if _, err := FromContext(ctx); !errors.Is(err, want) {
			t.Fatal(err)
		}
	}
	if count != 1 {
		t.Fatalf("collected %d times", count)
	}
}

func TestInconsistentExporterSampleIsRetriedOnce(t *testing.T) {
	nodes := []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "a", Labels: map[string]string{corev1.LabelOSStable: "linux"}}, Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}}}}
	for _, recovers := range []bool{true, false} {
		calls := 0
		snapshot, err := sampleNodes(t.Context(), nodes, map[string]string{"a": "exporter"}, func(context.Context, string) (Memory, error) {
			calls++
			if recovers && calls == 2 {
				return Memory{Total: 10, Available: 2}, nil
			}
			return Memory{}, errNegativeCache
		})
		if calls != 2 || (err == nil) != recovers || (snapshot != nil) != recovers {
			t.Fatalf("recovers=%t calls=%d snapshot=%v err=%v", recovers, calls, snapshot, err)
		}
	}
}
