package prometheus

import (
	"github.com/beclab/Olares/framework/app-service/pkg/nodememory"
	"testing"
)

func TestMergeNodeMetricsPreservesMissingDimensions(t *testing.T) {
	metric := func(name, node string, value float64) Metric {
		return Metric{MetricName: name, MetricData: MetricData{MetricValues: MetricValues{{Metadata: map[string]string{"node": node}, Sample: &Point{1, value}}}}}
	}
	result, err := mergeNodeMetrics([]Metric{metric("node_cpu_capacity", "part", 4), metric("node_disk_available", "part", 0), metric("node_cpu_capacity", "ready", 4), metric("node_cpu_utilisation", "ready", 0), metric("node_disk_capacity", "ready", 100), metric("node_disk_available", "ready", 0)}, nodememory.Snapshot{"new": {Total: 500, Available: 200}, "part": {Total: 500, Available: 200}, "ready": {Total: 500, Available: 200}})
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{"new", "part", "ready"} {
		u := result[node]
		incomplete := node != "ready"
		if u.MissingCPU != incomplete || u.MissingDisk != incomplete || u.MemoryAvailable != 200 {
			t.Fatalf("%s: %+v", node, u)
		}
	}
}
