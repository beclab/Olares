package utils

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"sync"

	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

// ClusterUsage is what the whole cluster is using right now. A figure that
// cannot be read is absent: an old or made-up number is worse than none on a
// machine somebody is trying to understand.
type ClusterUsage struct {
	CPUPercent  *float64 `json:"cpuPercent,omitempty"`
	GPUPercent  *float64 `json:"gpuPercent,omitempty"`
	MemoryUsed  *int64   `json:"memoryUsed,omitempty"`
	MemoryTotal *int64   `json:"memoryTotal,omitempty"`
	DiskUsed    *int64   `json:"diskUsed,omitempty"`
	DiskTotal   *int64   `json:"diskTotal,omitempty"`
}

const (
	monitoringNamespace = "kubesphere-monitoring-system"
	prometheusService   = "prometheus-k8s"

	diskFilter = `{device=~"/dev/.*", device!~"/dev/loop\\d+", job="node-exporter"}`
)

// The expressions are the ones the Olares dashboard uses for the same figures,
// so the two never show different numbers.
var usageQueries = map[string]string{
	"cpu":         `:node_cpu_utilisation:avg1m * 100`,
	"gpu":         `avg(DCGM_FI_DEV_GPU_UTIL)`,
	"memoryTotal": `sum(node:node_memory_bytes_total:sum)`,
	"memoryUsed":  `sum(node:node_memory_bytes_total:sum) - sum(node:node_memory_bytes_available:sum)`,
	"diskTotal":   `sum(max(node_filesystem_size_bytes` + diskFilter + `) by (device, instance))`,
	"diskUsed":    `sum(max(node_filesystem_size_bytes` + diskFilter + ` - node_filesystem_avail_bytes` + diskFilter + `) by (device, instance))`,
}

// GetClusterUsage reads the figures from the cluster's Prometheus. It goes
// through the API server, which every node can reach, workers included.
func GetClusterUsage(ctx context.Context) (*ClusterUsage, error) {
	client, err := GetKubeClient()
	if err != nil {
		return nil, err
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	values := map[string]float64{}
	var firstErr error
	for name, query := range usageQueries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			value, ok, err := queryPrometheus(ctx, client, query)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				klog.V(4).Infof("read cluster usage %s: %v", name, err)
				firstErr = err
			}
			if ok {
				values[name] = value
			}
		}()
	}
	wg.Wait()
	if len(values) == 0 && firstErr != nil {
		return nil, firstErr
	}

	usage := &ClusterUsage{
		CPUPercent: percentOf(values, "cpu"),
		GPUPercent: percentOf(values, "gpu"),
	}
	usage.MemoryUsed, usage.MemoryTotal = pairOf(values, "memoryUsed", "memoryTotal")
	usage.DiskUsed, usage.DiskTotal = pairOf(values, "diskUsed", "diskTotal")
	return usage, nil
}

func percentOf(values map[string]float64, name string) *float64 {
	value, ok := values[name]
	if !ok {
		return nil
	}
	value = min(max(value, 0), 100)
	return &value
}

// pairOf returns both figures or neither: used without total says nothing.
func pairOf(values map[string]float64, used, total string) (*int64, *int64) {
	u, okUsed := values[used]
	t, okTotal := values[total]
	if !okUsed || !okTotal || t <= 0 {
		return nil, nil
	}
	usedBytes, totalBytes := int64(max(u, 0)), int64(t)
	return &usedBytes, &totalBytes
}

func queryPrometheus(ctx context.Context, client kubernetes.Interface, query string) (float64, bool, error) {
	raw, err := client.CoreV1().Services(monitoringNamespace).
		ProxyGet("http", prometheusService, "9090", "/api/v1/query", map[string]string{"query": query}).
		DoRaw(ctx)
	if err != nil {
		return 0, false, err
	}
	return parseInstantQuery(raw)
}

// parseInstantQuery takes the single value out of an instant query's answer.
// An empty result is not an error: it is a figure this cluster does not have.
func parseInstantQuery(raw []byte) (float64, bool, error) {
	var answer struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Value [2]any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return 0, false, fmt.Errorf("parse the Prometheus answer: %w", err)
	}
	if answer.Status != "success" {
		return 0, false, fmt.Errorf("Prometheus: %s", answer.Error)
	}
	if len(answer.Data.Result) == 0 {
		return 0, false, nil
	}
	text, _ := answer.Data.Result[0].Value[1].(string)
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, false, fmt.Errorf("parse the Prometheus value %q: %w", text, err)
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false, nil
	}
	return value, true, nil
}
