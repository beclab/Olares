package validation

import (
	"context"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/pkg/compute"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"maps"
	"math"
	"slices"
	"sort"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/nodememory"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	podresources "k8s.io/component-helpers/resource"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Binding admission checks GPU Pods at their selected nodes. All other workloads,
// including CPU consumers of a mixed app, participate in the ordinary Pod checks.
func UnboundPodTemplates(cfg *appcfg.ApplicationConfig, templates []utils.WorkloadPodTemplate) []utils.WorkloadPodTemplate {
	out := make([]utils.WorkloadPodTemplate, 0, len(templates))
	for _, t := range templates {
		if !compute.WorkloadUsesAccelerator(cfg, &t.Workload, t.Spec) {
			out = append(out, t)
		}
	}
	return out
}

func unboundDeclaredMemory(cfg *appcfg.ApplicationConfig) int64 {
	if !cfg.UsesAccelerator() {
		return compute.AddedResourcesFromAppConfig(cfg).Memory
	}
	if !cfg.HasGPUConsumers() {
		return 0
	}
	var declared int64
	if cfg.Requirement.Memory != nil {
		declared = cfg.Requirement.Memory.Value()
	}
	for _, c := range cfg.GPUConsumers() {
		if mode, ok := cfg.SelectedConsumerMode(c); ok && mode.Mode == utils.CPUType {
			declared += compute.ConsumerRequirement(c, mode).RequiredMemory * int64(max(1, c.Replicas))
		}
	}
	return declared
}

func templateMemory(spec *corev1.PodSpec) int64 {
	pod := &corev1.Pod{Spec: *spec.DeepCopy()}
	// The API defaults requests from limits on Pods, not on their controller templates.
	for _, containers := range [][]corev1.Container{pod.Spec.InitContainers, pod.Spec.Containers} {
		for j := range containers {
			res := &containers[j].Resources
			if _, ok := res.Requests[corev1.ResourceMemory]; ok {
				continue
			}
			if limit, ok := res.Limits[corev1.ResourceMemory]; ok {
				if res.Requests == nil {
					res.Requests = corev1.ResourceList{}
				}
				res.Requests[corev1.ResourceMemory] = limit
			}
		}
	}
	requests := podresources.PodRequests(pod, podresources.PodResourcesOptions{})
	return requests.Memory().Value()
}

type podMemoryDemand struct {
	nodes       []string
	size, count int64
	daemon      bool
}

func memoryCandidates(spec *corev1.PodSpec, arch []string, capacity *apputils.RequestAvailability, sample nodememory.Snapshot) ([]string, error) {
	affinity := nodeaffinity.GetRequiredNodeAffinity(&corev1.Pod{Spec: *spec})
	var names []string
	for _, node := range capacity.Nodes {
		if _, ok := sample[node.Name]; !ok {
			continue
		}
		if spec.NodeName != "" && node.Name != spec.NodeName {
			continue
		}
		if len(arch) == 1 && node.Labels[corev1.LabelArchStable] != arch[0] {
			continue
		}
		match, err := affinity.Match(node)
		if err != nil {
			return nil, err
		}
		if match {
			names = append(names, node.Name)
		}
	}
	return names, nil
}

// Keep forced co-locations and replica counts without choosing a node on behalf of the scheduler.
func checkPodMemory(ctx context.Context, templates []utils.WorkloadPodTemplate, sample nodememory.Snapshot, cfg *appcfg.ApplicationConfig) (Decision, int64, error) {
	declared := unboundDeclaredMemory(cfg)
	if len(templates) == 0 {
		return ok(), declared, nil
	}
	var capacity *apputils.RequestAvailability
	var groups []podMemoryDemand
	var covered int64
	for _, t := range templates {
		if t.Replicas <= 0 {
			continue
		}
		size := templateMemory(&t.Spec)
		if c, ok := cfg.GPUConsumer(t.Workload.Name); ok {
			if mode, ok := cfg.SelectedConsumerMode(c); ok && mode.Mode == utils.CPUType {
				size = max(size, compute.ConsumerRequirement(c, mode).RequiredMemory)
			}
		}
		// A chart with only unquantified Pods falls back to its manifest.
		if size == 0 && declared == 0 {
			continue
		}
		if capacity == nil {
			var err error
			capacity, err = apputils.GetSchedulableRequestAvailability(ctx)
			if err != nil {
				return Decision{}, 0, err
			}
		}
		names, err := memoryCandidates(&t.Spec, cfg.SupportArch, capacity, sample)
		if err != nil {
			return Decision{}, 0, err
		}
		count := int64(t.Replicas)
		if t.DaemonSet {
			count = int64(len(names))
		}
		if size < 0 || size > (math.MaxInt64-covered)/max(count, 1) {
			return Decision{}, 0, fmt.Errorf("invalid workload memory demand")
		}
		covered += size * count
		groups = append(groups, podMemoryDemand{nodes: names, size: size, count: count, daemon: t.DaemonSet})
	}
	if capacity == nil {
		return ok(), declared, nil
	}
	remaining := map[string]int64{}
	for _, n := range capacity.Nodes {
		if m, ok := sample[n.Name]; ok {
			remaining[n.Name] = min(nodememory.Headroom(m.Available), capacity.MemoryByNode[n.Name])
		}
	}
	residual := max(0, declared-covered)
	// If just one unquantified workload remains, its placement constraints still apply.
	unknown := -1
	for i, g := range groups {
		if g.size == 0 && g.count > 0 {
			if unknown >= 0 {
				unknown = -2
				break
			}
			unknown = i
		}
	}
	if unknown >= 0 && residual > 0 {
		n := groups[unknown].count
		groups[unknown].size = 1 + (residual-1)/n
		residual = 0
	}
	fits, err := podMemoryFits(groups, remaining, residual)
	if err != nil {
		return Decision{}, 0, err
	}
	if !fits {
		return Decision{Resource: constants.Memory, Reason: constants.NodePressure, Message: "insufficient memory on eligible nodes for the application's Pods"}, 0, nil
	}
	return ok(), 0, nil
}

// Debit pinned workloads first, then assign whole replicas to eligible nodes.
// Trying distributions per workload avoids a recursion level for every replica.
func podMemoryFits(groups []podMemoryDemand, remaining map[string]int64, residual int64) (bool, error) {
	var flexible []podMemoryDemand
	if residual > 0 {
		flexible = append(flexible, podMemoryDemand{nodes: slices.Sorted(maps.Keys(remaining)), size: residual, count: 1})
	}
	for _, g := range groups {
		if g.size <= 0 || g.count == 0 {
			continue
		}
		if len(g.nodes) == 0 {
			return false, nil
		}
		if len(g.nodes) > 1 && !g.daemon {
			g.nodes = slices.Clone(g.nodes)
			slices.Sort(g.nodes)
			flexible = append(flexible, g)
			continue
		}
		for _, n := range g.nodes {
			count := g.count
			if g.daemon {
				count = 1
			}
			if remaining[n]/g.size < count {
				return false, nil
			}
			remaining[n] -= count * g.size
		}
	}
	sort.SliceStable(flexible, func(i, j int) bool {
		a, b := flexible[i], flexible[j]
		if len(a.nodes) != len(b.nodes) {
			return len(a.nodes) < len(b.nodes)
		}
		if a.size != b.size {
			return a.size > b.size
		}
		return slices.Compare(a.nodes, b.nodes) < 0
	})
	// A pathological chart must not monopolize an admission request. Budget
	// exhaustion is indeterminate, distinct from a proven memory shortage.
	const maxSteps = 50000
	steps := 0
	var place func(int, int, int64) (bool, error)
	place = func(group, node int, needed int64) (bool, error) {
		if group == len(flexible) {
			return true, nil
		}
		steps++
		if steps > maxSteps {
			return false, fmt.Errorf("workload memory placement exceeded %d search steps", maxSteps)
		}
		g := flexible[group]
		if needed == 0 {
			needed = g.count
		}
		if node >= len(g.nodes) {
			return false, nil
		}
		// The other eligible nodes bound how many replicas this node must take.
		minimum := needed
		for _, n := range g.nodes[node+1:] {
			minimum -= min(minimum, remaining[n]/g.size)
			if minimum == 0 {
				break
			}
		}
		n := g.nodes[node]
		maximum := min(needed, remaining[n]/g.size)
		if maximum < minimum {
			return false, nil
		}
		if group+1 == len(flexible) {
			return true, nil
		}
		for take := maximum; take >= minimum; take-- {
			remaining[n] -= take * g.size
			var fits bool
			var err error
			if take == needed {
				fits, err = place(group+1, 0, 0)
			} else {
				fits, err = place(group, node+1, needed-take)
			}
			remaining[n] += take * g.size
			if fits || err != nil {
				return fits, err
			}
		}
		return false, nil
	}
	return place(0, 0, 0)
}

// PendingPodTemplates reads the workload templates that will be scaled up.
func PendingPodTemplates(ctx context.Context, reader client.Client, cfg *appcfg.ApplicationConfig, includeShared bool) ([]utils.WorkloadPodTemplate, error) {
	if cfg.Namespace == "" || cfg.AppName == "" {
		return nil, fmt.Errorf("missing app namespace or release name for memory admission")
	}
	releases := map[string]string{cfg.Namespace: cfg.AppName}
	if includeShared && cfg.IsV2() {
		for _, chart := range cfg.SubCharts {
			if chart.Shared {
				releases[appcfg.ChartNamespace(&chart, cfg.OwnerName)] = chart.Name
			}
		}
	}
	var templates []utils.WorkloadPodTemplate
	for namespace, release := range releases {
		workloadCfg := cfg
		if namespace != cfg.Namespace {
			var err error
			workloadCfg, err = compute.SharedResumeConfig(ctx, reader, cfg)
			if err != nil {
				return nil, err
			}
		}
		// Dedicated app namespaces may also have workloads without Helm annotations.
		dedicated := namespace != "os-platform" && namespace != "os-framework" && namespace != "user-space-"+cfg.OwnerName && namespace != "user-system-"+cfg.OwnerName
		collect := func(obj client.Object, replicas *int32, template corev1.PodTemplateSpec) {
			if replicas == nil || *replicas != 0 {
				return
			}
			owner := obj.GetAnnotations()["meta.helm.sh/release-name"]
			if owner == release || owner == "" && (dedicated || obj.GetName() == release) {
				if compute.WorkloadUsesAccelerator(workloadCfg, obj, template.Spec) {
					return
				}
				count := int32(1)
				if !workloadCfg.IsV2() {
					count = workloadCfg.DesiredReplicas(obj.GetName())
				}
				templates = append(templates, utils.WorkloadPodTemplate{PodTemplateSpec: template, Workload: metav1.ObjectMeta{Name: obj.GetName(), Namespace: namespace, Annotations: obj.GetAnnotations()}, Replicas: count})
			}
		}
		var deployments appsv1.DeploymentList
		if err := reader.List(ctx, &deployments, client.InNamespace(namespace)); err != nil {
			return nil, err
		}
		for i := range deployments.Items {
			d := &deployments.Items[i]
			collect(d, d.Spec.Replicas, d.Spec.Template)
		}
		var sets appsv1.StatefulSetList
		if err := reader.List(ctx, &sets, client.InNamespace(namespace)); err != nil {
			return nil, err
		}
		for i := range sets.Items {
			s := &sets.Items[i]
			collect(s, s.Spec.Replicas, s.Spec.Template)
		}
	}
	return templates, nil
}
