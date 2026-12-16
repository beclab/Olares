package prometheus

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	apiserver_api "github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/nodememory"
	"github.com/prometheus/client_golang/api"
	apiv1 "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/common/model"
	"k8s.io/apimachinery/pkg/api/resource"
)

const MeteringDefaultTimeout = 20 * time.Second
const Endpoint = "http://prometheus-operated.kubesphere-monitoring-system.svc:9090"

type Level int

const (
	LevelCluster = 1 << iota
	LevelUser
)

type QueryOptions struct {
	Level    Level
	UserName string
}

type Monitoring interface {
	GetNamedMetrics(ctx context.Context, metrics []string, ts time.Time, opts QueryOptions) []Metric
}

// prometheus implements monitoring interface backed by Prometheus
type prometheus struct {
	client apiv1.API
}

func New(address string) (Monitoring, error) {
	cfg := api.Config{
		Address: address,
	}

	client, err := api.NewClient(cfg)
	return prometheus{client: apiv1.NewAPI(client)}, err
}

func (p prometheus) GetNamedMetrics(ctx context.Context, metrics []string, ts time.Time, opts QueryOptions) []Metric {
	var res []Metric
	var mtx sync.Mutex
	var wg sync.WaitGroup

	for _, metric := range metrics {
		wg.Add(1)
		go func(metric string) {
			parsedResp := Metric{MetricName: metric}

			value, _, err := p.client.Query(ctx, makeExpr(metric, opts), ts)
			if err != nil {
				parsedResp.Error = err.Error()
			} else {
				parsedResp.MetricData = parseQueryResp(value)
			}

			mtx.Lock()
			res = append(res, parsedResp)
			mtx.Unlock()

			wg.Done()
		}(metric)
	}

	wg.Wait()

	return res
}

func parseQueryResp(value model.Value) MetricData {
	res := MetricData{MetricType: MetricTypeVector}

	data, _ := value.(model.Vector)

	for _, v := range data {
		mv := MetricValue{
			Metadata: make(map[string]string),
		}

		for k, v := range v.Metric {
			mv.Metadata[string(k)] = string(v)
		}

		mv.Sample = &Point{float64(v.Timestamp) / 1000, float64(v.Value)}

		res.MetricValues = append(res.MetricValues, mv)
	}

	return res
}

func GetSortedNamespaceMetrics(m *Metric) NamespaceMetricSlice {
	var res NamespaceMetricSlice

	for _, v := range m.MetricData.MetricValues {
		r := struct {
			Namespace string
			Value     float64
		}{
			Namespace: v.Metadata["namespace"],
			Value:     v.Sample[1],
		}
		if r.Value > 0 {
			res = append(res, r)
		}
	}

	sort.Sort(res)
	return res
}

func GetSortedUserMetrics(m *Metric) UserMetricSlice {
	var res UserMetricSlice
	if len(m.MetricData.MetricValues) > 1 {
		value := m.MetricData.MetricValues[0]
		r := struct {
			User  string
			Value float64
		}{
			User:  value.Metadata["user"],
			Value: value.Sample[1],
		}
		if r.Value > 0 {
			res = append(res, r)
		}
	}
	sort.Sort(res)
	return res
}

func makeUserMetricExpr(tmpl string, username string) string {
	var userSelector string
	if username != "" {
		userSelector = fmt.Sprintf(`user=~"%s"`, username)
	}
	return strings.Replace(tmpl, "$1", userSelector, -1)
}

func makeExpr(metric string, opts QueryOptions) string {
	tmpl := promQLTemplates[metric]
	switch opts.Level {
	case LevelCluster:
		return tmpl
	case LevelUser:
		return makeUserMetricExpr(tmpl, opts.UserName)
	default:
		return tmpl
	}
}

func GetNodeCpuResource(ctx context.Context) (map[string]apiserver_api.CPUInfo, error) {
	p, err := New(Endpoint)
	if err != nil {
		return nil, err
	}
	opts := QueryOptions{Level: LevelCluster}
	result := make(map[string]apiserver_api.CPUInfo)

	metrics := p.GetNamedMetrics(ctx, []string{"node_cpu_frequency_max_hertz", "node_cpu_info"}, time.Now(), opts)

	freqByInstance := make(map[string]float64)
	vendorByInstance := make(map[string]string)
	modelNameByInstance := make(map[string]string)
	modelByInstance := make(map[string]string)

	for _, m := range metrics {
		switch m.MetricName {
		case "node_cpu_frequency_max_hertz":
			for _, mv := range m.MetricData.MetricValues {
				inst := mv.Metadata["instance"]
				if inst == "" || mv.Sample == nil {
					continue
				}
				val := mv.Sample[1]
				if val > freqByInstance[inst] {
					freqByInstance[inst] = val
				}
			}
		case "node_cpu_info":
			for _, mv := range m.MetricData.MetricValues {
				inst := mv.Metadata["instance"]
				if inst == "" {
					continue
				}
				if _, ok := vendorByInstance[inst]; !ok {
					v := mv.Metadata["vendor"]
					if v == "" {
						v = mv.Metadata["vendor_id"]
					}
					vendorByInstance[inst] = v
				}
				if _, ok := modelNameByInstance[inst]; !ok {
					if mn, ok := mv.Metadata["model_name"]; ok && mn != "" {
						modelNameByInstance[inst] = mn
					}
				}
				if _, ok := modelByInstance[inst]; !ok {
					if ms, ok := mv.Metadata["model"]; ok {
						modelByInstance[inst] = ms
					}
				}
			}
		}
	}

	for inst := range vendorByInstance {
		result[inst] = apiserver_api.CPUInfo{
			Frequency: int(freqByInstance[inst]),
			Model:     modelByInstance[inst],
			ModelName: modelNameByInstance[inst],
			Vendor:    vendorByInstance[inst],
		}
	}
	return result, nil
}

type NodeResourceUsage struct {
	MissingCPU      bool `json:"-"`
	MissingDisk     bool `json:"-"`
	CPUCapacity     int64
	CPUUtilization  float64
	MemoryCapacity  int64
	MemoryAvailable int64
	DiskCapacity    int64
	DiskAvailable   int64
}

func GetNodeResourceUsage(ctx context.Context) (map[string]NodeResourceUsage, error) {
	p, err := New(Endpoint)
	if err != nil {
		return nil, err
	}
	opts := QueryOptions{Level: LevelCluster}
	memory, err := nodememory.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	names := []string{"node_cpu_capacity", "node_cpu_utilisation", "node_disk_capacity", "node_disk_available"}
	if memory == nil {
		names = append(names, "node_memory_capacity", "node_memory_available")
	}
	metrics := p.GetNamedMetrics(ctx, names, time.Now(), opts)
	return mergeNodeMetrics(metrics, memory)
}

func mergeNodeMetrics(metrics []Metric, memory nodememory.Snapshot) (map[string]NodeResourceUsage, error) {
	type observations struct{ cpuCapacity, cpuUsage, diskCapacity, diskAvailable bool }
	seen := make(map[string]observations)
	result := make(map[string]NodeResourceUsage)
	for _, m := range metrics {
		if m.Error != "" {
			return nil, fmt.Errorf("query %s: %s", m.MetricName, m.Error)
		}
		for _, mv := range m.MetricData.MetricValues {
			if mv.Sample == nil {
				continue
			}
			node := mv.Metadata["node"]
			if node == "" {
				node = mv.Metadata["instance"]
			}
			if node == "" {
				continue
			}
			usage := result[node]
			obs := seen[node]
			switch m.MetricName {
			case "node_cpu_capacity":
				obs.cpuCapacity = true
				usage.CPUCapacity = int64(mv.Sample[1] * 1000)
			case "node_cpu_utilisation":
				obs.cpuUsage = true
				usage.CPUUtilization = mv.Sample[1]
			case "node_memory_capacity":
				usage.MemoryCapacity = int64(mv.Sample[1])
			case "node_memory_available":
				usage.MemoryAvailable = int64(mv.Sample[1])
			case "node_disk_capacity":
				obs.diskCapacity = true
				usage.DiskCapacity = int64(mv.Sample[1])
			case "node_disk_available":
				obs.diskAvailable = true
				usage.DiskAvailable = int64(mv.Sample[1])
			}
			seen[node] = obs
			result[node] = usage
		}
	}
	if memory != nil {
		for node := range result {
			if _, ok := memory[node]; !ok {
				delete(result, node)
			}
		}
		for node, sample := range memory {
			usage := result[node]
			usage.MemoryCapacity = sample.Total
			usage.MemoryAvailable = sample.Available
			result[node] = usage
		}
	}
	if memory != nil {
		for node, usage := range result {
			obs := seen[node]
			usage.MissingCPU = !obs.cpuCapacity || !obs.cpuUsage
			usage.MissingDisk = !obs.diskCapacity || !obs.diskAvailable
			result[node] = usage
		}
	}
	return result, nil
}

func GetCurUserResource(ctx context.Context, username string) (*ClusterMetrics, error) {
	p, err := New(Endpoint)
	if err != nil {
		return nil, err
	}
	opts := QueryOptions{
		Level:    LevelUser,
		UserName: username,
	}
	metrics := p.GetNamedMetrics(ctx, []string{"user_cpu_usage", "user_memory_usage"}, time.Now(), opts)
	cpuS, err := kubesphere.GetUserCPULimit(ctx, username)
	if err != nil && err.Error() != "user annotation bytetrade.io/user-cpu-limit not found" {
		return nil, err
	}
	memoryS, err := kubesphere.GetUserMemoryLimit(ctx, username)
	if err != nil && err.Error() != "user annotation bytetrade.io/user-memory-limit not found" {
		return nil, err
	}
	cpuLimit, memoryLimit := float64(0), float64(0)
	if cpuS != "" {
		c, _ := resource.ParseQuantity(cpuS)
		cpuLimit = c.AsApproximateFloat64()
	}
	if memoryS != "" {
		m, _ := resource.ParseQuantity(memoryS)
		memoryLimit = m.AsApproximateFloat64()
	}
	var userMetrics ClusterMetrics
	userMetrics.CPU.Total = cpuLimit
	userMetrics.Memory.Total = memoryLimit

	for _, m := range metrics {
		switch m.MetricName {
		case "user_cpu_usage":
			userMetrics.CPU.Usage = GetValue(&m)
		case "user_memory_usage":
			userMetrics.Memory.Usage = GetValue(&m)
		}
	}
	opts = QueryOptions{
		Level: LevelCluster,
	}
	cMetrics := p.GetNamedMetrics(ctx, []string{"cluster_cpu_total", "cluster_memory_total"}, time.Now(), opts)
	for _, m := range cMetrics {
		switch m.MetricName {
		case "cluster_cpu_total":
			if userMetrics.CPU.Total == 0 {
				userMetrics.CPU.Total = GetValue(&m)
			}
		case "cluster_memory_total":
			if userMetrics.Memory.Total == 0 {
				userMetrics.Memory.Total = GetValue(&m)
			}
		}
	}

	return &userMetrics, nil
}

func GetValue(m *Metric) float64 {
	if len(m.MetricData.MetricValues) == 0 {
		return float64(0)
	}
	return m.MetricData.MetricValues[0].Sample[1]
}
