// Package nodememory samples the Linux memory counters used by Olares admission.
package nodememory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sync"
	"time"

	"github.com/prometheus/common/expfmt"
	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// AdmissionReserve is the headroom kept on each node after admitting a workload.
const AdmissionReserve int64 = 3584 << 20

var errNegativeCache = errors.New("exporter reported Cached below Shmem")

const exporterNamespace = "kubesphere-monitoring-system"

var exporterPod = regexp.MustCompile(`^node-exporter-[a-z0-9]{5}$`)

type Memory struct{ Total, Available int64 }
type Snapshot map[string]Memory

func (s Snapshot) Cluster() Memory {
	var total Memory
	for _, m := range s {
		total.Total += m.Total
		total.Available += m.Available
	}
	return total
}

func Headroom(available int64) int64 {
	return max(0, available-AdmissionReserve)
}

func (s Snapshot) Headroom() int64 {
	var bytes int64
	for _, node := range s {
		bytes += Headroom(node.Available)
	}
	return bytes
}

type requestKey struct{}
type collectFunc func() (Snapshot, error)

// WithSample shares a single lazy observation (including errors) between the
// cluster and binding checks. A new HTTP request always gets a new observation.
func WithSample(ctx context.Context, collect func(context.Context) (Snapshot, error)) context.Context {
	return context.WithValue(ctx, requestKey{}, collectFunc(sync.OnceValues(func() (Snapshot, error) { return collect(ctx) })))
}

func Enabled(ctx context.Context) bool { return ctx.Value(requestKey{}) != nil }

// FromContext returns nil for operations that use historical monitoring.
func FromContext(ctx context.Context) (Snapshot, error) {
	if get, ok := ctx.Value(requestKey{}).(collectFunc); ok {
		return get()
	}
	return nil, nil
}

func Collect(ctx context.Context, cfg *rest.Config, kube kubernetes.Interface) (Snapshot, error) {
	if cfg == nil {
		return nil, fmt.Errorf("missing Kubernetes configuration for live memory sampling")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	nodes, err := kube.CoreV1().Nodes().List(ctx, metav1.ListOptions{LabelSelector: "kubernetes.io/os=linux,!node-role.kubernetes.io/edge"})
	if err != nil {
		return nil, fmt.Errorf("list nodes for live memory: %w", err)
	}
	slices, err := kube.DiscoveryV1().EndpointSlices(exporterNamespace).List(ctx, metav1.ListOptions{LabelSelector: discoveryv1.LabelServiceName + "=node-exporter"})
	if err != nil {
		return nil, fmt.Errorf("list node exporter endpoints: %w", err)
	}
	daemon, err := kube.AppsV1().DaemonSets(exporterNamespace).Get(ctx, "node-exporter", metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read node exporter owner: %w", err)
	}
	if daemon.UID == "" || daemon.DeletionTimestamp != nil || slices.Continue != "" {
		return nil, fmt.Errorf("incomplete node exporter inventory")
	}
	targets := map[string]string{}
	type endpoint struct {
		uid  types.UID
		node string
	}
	refs := map[string]endpoint{}
	for _, slice := range slices.Items {
		for _, ep := range slice.Endpoints {
			if ep.NodeName == nil || ep.TargetRef == nil || ep.TargetRef.Kind != "Pod" || ep.TargetRef.Name == "" ||
				(ep.Conditions.Ready != nil && !*ep.Conditions.Ready) || (ep.Conditions.Terminating != nil && *ep.Conditions.Terminating) {
				continue
			}
			ref := *ep.TargetRef
			if ref.Namespace != exporterNamespace || ref.UID == "" || !exporterPod.MatchString(ref.Name) {
				return nil, fmt.Errorf("invalid exporter reference on %s", *ep.NodeName)
			}
			if old, ok := refs[ref.Name]; ok && (old.uid != ref.UID || old.node != *ep.NodeName) {
				return nil, fmt.Errorf("inconsistent exporter reference")
			}
			refs[ref.Name] = endpoint{ref.UID, *ep.NodeName}
			targets[*ep.NodeName] = ref.Name
		}
	}
	return sampleNodes(ctx, nodes.Items, targets, func(ctx context.Context, pod string) (Memory, error) {
		p, err := kube.CoreV1().Pods(exporterNamespace).Get(ctx, pod, metav1.GetOptions{})
		if err != nil {
			return Memory{}, err
		}
		ref := refs[pod]
		if p.UID != ref.uid || p.Spec.NodeName != ref.node || p.DeletionTimestamp != nil ||
			p.Spec.ServiceAccountName != "node-exporter" || !metav1.IsControlledBy(p, daemon) {
			return Memory{}, fmt.Errorf("unverified node exporter pod")
		}
		target := kube.CoreV1().RESTClient().Get().Namespace(exporterNamespace).Resource("pods").Name(pod).SubResource("portforward").URL()
		return scrape(ctx, cfg, target)
	})
}

// Eligible reports whether a node can contribute new workload capacity.
func Eligible(node *corev1.Node) bool {
	if node.Labels[corev1.LabelOSStable] != "linux" {
		return false
	}
	if _, edge := node.Labels["node-role.kubernetes.io/edge"]; edge || node.Spec.Unschedulable {
		return false
	}
	for _, c := range node.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func sampleNodes(ctx context.Context, nodes []corev1.Node, targets map[string]string, read func(context.Context, string) (Memory, error)) (Snapshot, error) {
	snapshot := Snapshot{}
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	var mu sync.Mutex
	for _, node := range nodes {
		if !Eligible(&node) {
			continue
		}
		name, pod := node.Name, targets[node.Name]
		group.Go(func() error {
			if pod == "" {
				return fmt.Errorf("missing ready node exporter for %s", name)
			}
			m, err := read(ctx, pod)
			if errors.Is(err, errNegativeCache) && ctx.Err() == nil {
				m, err = read(ctx, pod)
			}
			if err != nil {
				return fmt.Errorf("sample memory on %s: %w", name, err)
			}
			mu.Lock()
			snapshot[name] = m
			mu.Unlock()
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	if len(snapshot) == 0 {
		return nil, fmt.Errorf("no ready nodes with memory metrics")
	}
	return snapshot, nil
}

func parseMemory(r io.Reader) (Memory, error) {
	var parser expfmt.TextParser
	families, err := parser.TextToMetricFamilies(r)
	if err != nil {
		return Memory{}, err
	}
	value := func(key string) (int64, error) {
		name := "node_memory_" + key + "_bytes"
		metrics := families[name].GetMetric()
		if len(metrics) != 1 || metrics[0].Gauge == nil || metrics[0].Gauge.Value == nil {
			return 0, fmt.Errorf("missing or ambiguous gauge %s", name)
		}
		v := metrics[0].Gauge.GetValue()
		if math.IsNaN(v) || v < 0 || v >= math.MaxInt64 || math.Trunc(v) != v {
			return 0, fmt.Errorf("invalid %s: %g", name, v)
		}
		return int64(v), nil
	}
	total, err := value("MemTotal")
	if err != nil {
		return Memory{}, err
	}
	cached, err := value("Cached")
	if err != nil {
		return Memory{}, err
	}
	shmem, err := value("Shmem")
	if err != nil {
		return Memory{}, err
	}
	m := Memory{Total: total, Available: cached - shmem}
	if m.Available < 0 {
		return Memory{}, errNegativeCache
	}
	if total == 0 || m.Available > total {
		return Memory{}, fmt.Errorf("invalid total or reclaimable cache")
	}
	for _, key := range []string{"MemFree", "Buffers", "SReclaimable"} {
		v, err := value(key)
		if err != nil {
			return Memory{}, err
		}
		if v > total-m.Available {
			return Memory{}, fmt.Errorf("available memory exceeds total")
		}
		m.Available += v
	}
	return m, nil
}
