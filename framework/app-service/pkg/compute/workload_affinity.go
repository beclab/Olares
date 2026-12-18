package compute

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"helm.sh/helm/v3/pkg/kube"
	"k8s.io/client-go/kubernetes/scheme"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A legacy binding is shared by all opted-in workloads. A named consumer has
// its own binding. Kubernetes ORs the terms inside each workload selector.
type workloadNodeAffinity []*nodeaffinity.LazyErrorNodeSelector

func compileNodeSelectors(selectors []*corev1.NodeSelector) workloadNodeAffinity {
	var out workloadNodeAffinity
	for _, selector := range selectors {
		out = append(out, nodeaffinity.NewLazyErrorNodeSelector(selector))
	}
	return out
}

func (a workloadNodeAffinity) matches(node Node) bool {
	for _, selector := range a {
		match, err := selector.Match(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: node.NodeName, Labels: node.labels}})
		if err != nil || !match {
			return false
		}
	}
	return true
}

// IncompatibleUpgradeBinding checks the allocations retained by the target chart.
// A running workload already holds these resources, so checking a retained
// binding needs only the target's hard placement rules and current node labels.
func IncompatibleUpgradeBinding(ctx context.Context, c client.Client, cfg *appcfg.ApplicationConfig) (*Allocation, error) {
	if len(cfg.GPUNodeSelectors) == 0 {
		return nil, nil
	}
	rows, err := FindAllocationsForApp(ctx, c, cfg.AppName, cfg.OwnerName)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	reqs, err := ConsumerRequirements(cfg)
	if err != nil {
		return nil, err
	}
	if !cfg.HasGPUConsumers() {
		if req, ok := SelectedRequirement(cfg); ok {
			reqs = []Requirement{req}
		}
	}
	reqs = slices.DeleteFunc(reqs, func(req Requirement) bool { return req.Mode == utils.CPUType })
	nodes, err := loadNodeResources(ctx, c)
	if err != nil {
		return nil, err
	}
	for _, req := range reqs {
		if len(req.requiredAffinity) == 0 {
			continue
		}
		migrateLegacy := len(reqs) == 1 && LegacyRowsFitConsumer(req, rows)
		for i, row := range rows {
			if row.Mode != req.Mode || (row.Consumer != req.Consumer && !migrateLegacy) {
				continue
			}
			node, ok := findNode(nodes, row.NodeName)
			if !ok || !req.requiredAffinity.matches(node) {
				return &rows[i], nil
			}
		}
	}
	return nil, nil
}

// A legacy chart can request accelerator resources directly or ask the GPU
// webhook to inject them. Both workloads must fit the chart's hard placement.
func usesLegacyGPU(cfg *appcfg.ApplicationConfig, obj metav1.Object, spec corev1.PodSpec) bool {
	if inject := obj.GetAnnotations()[constants.ApplicationGPUInjectAnnotation]; inject != "" && inject != "false" {
		return true
	}
	mode, ok := cfg.SelectedResourceMode()
	if !ok {
		return false
	}
	capability := CapabilityFor(mode.Mode)
	if capability.ExtendedResource == "" {
		return false
	}
	keys := []corev1.ResourceName{corev1.ResourceName(capability.ExtendedResource)}
	if capability.MemoryResource != "" {
		keys = append(keys, corev1.ResourceName(capability.MemoryResource))
	}
	if mode.Mode == utils.IntelType {
		// Integrated Intel GPUs can register with either i915 or xe.
		keys = append(keys, constants.IntelGPU)
	}
	usesDevice := func(c corev1.Container) bool {
		for _, key := range keys {
			request, limit := c.Resources.Requests[key], c.Resources.Limits[key]
			if request.Sign() > 0 || limit.Sign() > 0 {
				return true
			}
		}
		return false
	}
	return slices.ContainsFunc(spec.Containers, usesDevice) || slices.ContainsFunc(spec.InitContainers, usesDevice)
}

// WorkloadUsesAccelerator identifies the Pods whose node is validated by the binding path.
func WorkloadUsesAccelerator(cfg *appcfg.ApplicationConfig, obj metav1.Object, spec corev1.PodSpec) bool {
	if cfg.HasGPUConsumers() {
		consumer, found := cfg.GPUConsumer(obj.GetName())
		if !found {
			return false
		}
		mode, ok := cfg.SelectedConsumerMode(consumer)
		return ok && mode.Mode != utils.CPUType
	}
	return cfg.UsesAccelerator() && usesLegacyGPU(cfg, obj, spec)
}

// collectGPUNodeSelectors records only GPU workloads. The workload's nodeSelector
// and required node affinity are both hard constraints; preferred terms are not.
// Ignore an injected hostname on a live pod template when the user rebinds the card.
// A hostname in the rendered chart is an explicit requirement and remains in force.
func collectGPUNodeSelectors(cfg *appcfg.ApplicationConfig, obj metav1.Object, spec corev1.PodSpec, rendered bool, out map[string][]*corev1.NodeSelector) error {
	key := ""
	if cfg.HasGPUConsumers() {
		key = obj.GetName()
		if option, ok := cfg.WorkloadOptions[key]; !ok || option.Accelerator == nil {
			return nil
		}
	} else if !usesLegacyGPU(cfg, obj, spec) {
		return nil
	}
	if a := spec.Affinity; a != nil && a.NodeAffinity != nil && a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution != nil {
		required := a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
		if _, err := nodeaffinity.NewNodeSelector(required); err != nil {
			return fmt.Errorf("invalid required node affinity for %s/%s: %w", cfg.Namespace, obj.GetName(), err)
		}
		out[key] = append(out[key], required)
	}
	var labels []corev1.NodeSelectorRequirement
	for _, label := range slices.Sorted(maps.Keys(spec.NodeSelector)) {
		if rendered || label != corev1.LabelHostname {
			labels = append(labels, corev1.NodeSelectorRequirement{Key: label, Operator: corev1.NodeSelectorOpIn, Values: []string{spec.NodeSelector[label]}})
		}
	}
	term := corev1.NodeSelectorTerm{MatchExpressions: labels}
	if spec.NodeName != "" {
		term.MatchFields = []corev1.NodeSelectorRequirement{{Key: metav1.ObjectNameField, Operator: corev1.NodeSelectorOpIn, Values: []string{spec.NodeName}}}
	}
	if len(labels) > 0 || len(term.MatchFields) > 0 {
		out[key] = append(out[key], &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{term}})
	}
	return nil
}

// RenderedGPUNodeSelectors captures the original chart's placement for both HTTP
// admission and the later allocation by the lifecycle worker.
func RenderedGPUNodeSelectors(cfg *appcfg.ApplicationConfig, resources kube.ResourceList) (map[string][]*corev1.NodeSelector, error) {
	out := make(map[string][]*corev1.NodeSelector)
	for _, r := range resources {
		if r.Namespace != "" && r.Namespace != cfg.Namespace {
			continue
		}
		var obj metav1.Object
		var spec corev1.PodSpec
		switch r.Object.GetObjectKind().GroupVersionKind().GroupKind() {
		case appsv1.SchemeGroupVersion.WithKind("Deployment").GroupKind():
			var d appsv1.Deployment
			if err := scheme.Scheme.Convert(r.Object, &d, nil); err != nil {
				return nil, err
			}
			obj, spec = &d, d.Spec.Template.Spec
		case appsv1.SchemeGroupVersion.WithKind("StatefulSet").GroupKind():
			var s appsv1.StatefulSet
			if err := scheme.Scheme.Convert(r.Object, &s, nil); err != nil {
				return nil, err
			}
			obj, spec = &s, s.Spec.Template.Spec
		default:
			continue
		}
		if err := collectGPUNodeSelectors(cfg, obj, spec, true, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func readWorkloadNodeAffinity(ctx context.Context, c client.Client, cfg *appcfg.ApplicationConfig) (map[string]workloadNodeAffinity, error) {
	if cfg.Namespace == "" {
		return nil, nil
	}
	raw := make(map[string][]*corev1.NodeSelector)
	collect := func(obj metav1.Object, spec corev1.PodSpec) error {
		if obj.GetAnnotations()["meta.helm.sh/release-name"] != cfg.AppName {
			return nil
		}
		return collectGPUNodeSelectors(cfg, obj, spec, false, raw)
	}
	var deployments appsv1.DeploymentList
	namespace := client.InNamespace(cfg.Namespace)
	if err := c.List(ctx, &deployments, namespace); err != nil {
		return nil, err
	}
	for i := range deployments.Items {
		d := &deployments.Items[i]
		if err := collect(d, d.Spec.Template.Spec); err != nil {
			return nil, err
		}
	}
	var statefulSets appsv1.StatefulSetList
	if err := c.List(ctx, &statefulSets, namespace); err != nil {
		return nil, err
	}
	for i := range statefulSets.Items {
		s := &statefulSets.Items[i]
		if err := collect(s, s.Spec.Template.Spec); err != nil {
			return nil, err
		}
	}
	out := make(map[string]workloadNodeAffinity, len(raw))
	for key, terms := range raw {
		out[key] = compileNodeSelectors(terms)
	}
	return out, nil
}
