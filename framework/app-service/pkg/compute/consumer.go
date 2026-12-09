package compute

import (
	"context"
	"errors"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"maps"
	"math"
	"sort"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/nodememory"
	"github.com/beclab/Olares/framework/app-service/pkg/prometheus"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var (
	ErrConsumerRequired = errors.New("the app has several GPU consumers; name the consumer the binding is for")
	ErrUnknownConsumer  = errors.New("the app declares no such GPU consumer")
	// ErrConsumerUnplaceable is wrapped by every failure to find cards for a
	// consumer; the message names the consumer and why.
	ErrConsumerUnplaceable   = errors.New("no available compute resource for GPU consumer")
	ErrCrossNodeGPUSelection = errors.New("GPU workloads require cards on different nodes")
)

// ConsumerRequirement is the requirement of one consumer in its chosen mode.
func ConsumerRequirement(consumer appcfg.GPUConsumer, mode appcfg.ResourceMode) Requirement {
	req := RequirementFromMode(mode)
	req.Consumer = consumer.Name
	req.PerPod = consumer.PerPod
	req.Replicas = consumer.Replicas
	return req
}

// ConsumerRequirements resolves every consumer of the app in its chosen mode,
// in placement order.
func ConsumerRequirements(appConfig *appcfg.ApplicationConfig) ([]Requirement, error) {
	consumers := appConfig.GPUConsumers()
	out := make([]Requirement, 0, len(consumers))
	for _, consumer := range consumers {
		mode, ok := appConfig.SelectedConsumerMode(consumer)
		if !ok {
			return nil, fmt.Errorf("no compute mode selected for GPU consumer %s", consumer.Name)
		}
		req := ConsumerRequirement(consumer, mode)
		req.requiredAffinity = compileNodeSelectors(appConfig.GPUNodeSelectors[consumer.Name])
		out = append(out, req)
	}
	return out, nil
}

// ConsumerRequirementFor resolves one consumer by name. An empty name is
// accepted when the app has exactly one consumer.
func ConsumerRequirementFor(appConfig *appcfg.ApplicationConfig, name string) (Requirement, error) {
	reqs, err := ConsumerRequirements(appConfig)
	if err != nil {
		return Requirement{}, err
	}
	if name == "" {
		if len(reqs) == 1 {
			return reqs[0], nil
		}
		return Requirement{}, ErrConsumerRequired
	}
	for _, req := range reqs {
		if req.Consumer == name {
			return req, nil
		}
	}
	return Requirement{}, fmt.Errorf("%w: %s", ErrUnknownConsumer, name)
}

// AutoSelectConsumerModes picks a mode for every consumer that declares
// several. Consumers whose choice is ambiguous are returned so the caller can
// ask the user; the error is reserved for consumers no mode of which can run.
func AutoSelectConsumerModes(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig, chosen map[string]string) (map[string]string, []string, error) {
	var nodes corev1.NodeList
	if err := c.List(ctx, &nodes); err != nil {
		return nil, nil, fmt.Errorf("auto select consumer modes: list nodes: %w", err)
	}
	clusterGPUTypes, err := utils.GetAllGpuTypesFromNodes(&nodes)
	if err != nil {
		return nil, nil, fmt.Errorf("auto select consumer modes: %w", err)
	}
	return autoSelectConsumerModes(appConfig.GPUConsumers(), chosen, clusterGPUTypes)
}

func autoSelectConsumerModes(consumers []appcfg.GPUConsumer, chosen map[string]string, clusterGPUTypes map[string]struct{}) (map[string]string, []string, error) {
	out := make(map[string]string, len(consumers))
	var ambiguous []string
	for _, consumer := range consumers {
		if mode := chosen[consumer.Name]; mode != "" {
			if !consumerDeclaresMode(consumer, mode) {
				return nil, nil, fmt.Errorf("GPU consumer %s does not declare mode %s", consumer.Name, mode)
			}
			out[consumer.Name] = mode
			continue
		}
		modes := make([]string, 0, len(consumer.Modes))
		for _, mode := range consumer.Modes {
			modes = append(modes, mode.Mode)
		}
		mode, err := autoSelectModeFromInputs(modes, clusterGPUTypes)
		if errors.Is(err, ErrAmbiguousComputeMode) {
			ambiguous = append(ambiguous, consumer.Name)
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("GPU consumer %s: %w", consumer.Name, err)
		}
		out[consumer.Name] = mode
	}
	for name := range chosen {
		if !containsConsumer(consumers, name) {
			return nil, nil, fmt.Errorf("%w: %s", ErrUnknownConsumer, name)
		}
	}
	return out, ambiguous, nil
}

func consumerDeclaresMode(consumer appcfg.GPUConsumer, mode string) bool {
	for _, m := range consumer.Modes {
		if m.Mode == mode {
			return true
		}
	}
	return false
}

func containsConsumer(consumers []appcfg.GPUConsumer, name string) bool {
	for _, consumer := range consumers {
		if consumer.Name == name {
			return true
		}
	}
	return false
}

// ConsumerPlan is the install plan of one consumer: every mode it declares,
// judged against the cluster.
type ConsumerPlan struct {
	Consumer string           `json:"consumer"`
	Modes    []ModePlanResult `json:"modes"`
}

func calculateConsumerPlans(appConfig *appcfg.ApplicationConfig, nodes []Node) []ConsumerPlan {
	consumers := appConfig.GPUConsumers()
	out := make([]ConsumerPlan, 0, len(consumers))
	for _, consumer := range consumers {
		plan := ConsumerPlan{Consumer: consumer.Name}
		for _, mode := range consumer.Modes {
			plan.Modes = append(plan.Modes, EvaluateInstallMode(ConsumerRequirement(consumer, mode), nodes))
		}
		out = append(out, plan)
	}
	return out
}

// BuildConsumerInstallPlans is BuildInstallComputePlan for apps declaring
// workload accelerators.
func BuildConsumerInstallPlans(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig) ([]ConsumerPlan, error) {
	nodes, err := FetchNodeComputeAllocations(ctx, c)
	if err != nil {
		return nil, err
	}
	return calculateConsumerPlans(appConfig, nodes), nil
}

// consumersInstallable runs the install placement against the current
// cluster without recording it, so the check and the allocation agree.
func consumersInstallable(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig) error {
	reqs, err := ConsumerRequirements(appConfig)
	if err != nil {
		return err
	}
	if appConfig.NeedsGPUSelectionAtInstall() {
		// Read hardware and card sharing modes without loading live bindings.
		nodes, err := loadSchedulableNodeResources(ctx, c)
		if err != nil {
			return err
		}
		return checkManualInstallCapacity(ctx, appConfig, reqs, nodes)
	}
	nodes, err := FetchNodeComputeAllocationsExcludingApp(ctx, c, appConfig.AppName, appConfig.OwnerName)
	if err != nil {
		return err
	}
	pressure, err := fetchLaunchPressure(ctx)
	if err != nil {
		return err
	}
	_, _, err = placeConsumers(appConfig, reqs, nil, nodes, pressure)
	return err
}

// addedResourcesForConsumers adds every consumer's per-pod demand times its
// declared replicas to the app-level demand.
func addedResourcesForConsumers(appConfig *appcfg.ApplicationConfig, base AddedResources) AddedResources {
	reqs, err := ConsumerRequirements(appConfig)
	if err != nil {
		return base
	}
	for _, req := range reqs {
		replicas := int64(req.Replicas)
		if replicas < 1 {
			replicas = 1
		}
		base.CPU += req.RequiredCPU * replicas
		base.Memory += req.RequiredMemory * replicas
		base.Disk += req.RequiredDisk
	}
	return base
}

func withoutConsumerAllocations(allocations []Allocation, appName, owner, consumer string) []Allocation {
	out := make([]Allocation, 0, len(allocations))
	for _, allocation := range allocations {
		if allocation.AppName == appName && allocation.Owner == owner && allocation.Consumer == consumer {
			continue
		}
		out = append(out, allocation)
	}
	return out
}

func appAllocations(allocations []Allocation, appName, owner string) []Allocation {
	out := make([]Allocation, 0)
	for _, allocation := range allocations {
		if allocation.AppName == appName && allocation.Owner == owner {
			out = append(out, allocation)
		}
	}
	return out
}

// replaceAppAllocationsWith swaps every row of the app for rows, which may be
// empty.
func replaceAppAllocationsWith(allocations []Allocation, appName, owner string, rows []Allocation) []Allocation {
	next := withoutAppAllocations(allocations, appName, owner)
	return append(next, rows...)
}

// validateSplitSelection enforces what lets HAMi carve a split consumer's
// cards into equal groups that each sit on one node.
func validateSplitSelection(req Requirement, resolved []resolvedSelection) *BindingValidationResult {
	replicas := int(req.Replicas)
	cards := len(resolved)
	if replicas <= 0 || cards == 0 || cards%replicas != 0 {
		return invalidBinding("split-cards-not-divisible")
	}
	k := cards / replicas
	perNode := map[string]int{}
	for _, item := range resolved {
		perNode[item.node.NodeName]++
	}
	for _, count := range perNode {
		if count%k != 0 {
			return invalidBinding("split-group-not-on-one-node")
		}
	}
	return nil
}

// pickSplitSelection forms Replicas groups of k cards, each group on one
// node, trying the smallest k first.
func pickSplitSelection(req Requirement, availability *AvailabilityResult, pressure PressureSnapshot, opts allocationOptions) ([]BindingSelection, bool) {
	replicas := int(req.Replicas)
	if availability == nil || replicas <= 0 {
		return nil, false
	}
	type candidate struct {
		option DeviceOption
		amount int64
	}
	nodes := append([]NodeOption(nil), availability.Nodes...)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeName < nodes[j].NodeName })
	perNode := make([][]candidate, len(nodes))
	maxCards := 0
	for i, node := range nodes {
		for _, supportType := range supportTypeOrder(req.Mode) {
			for _, option := range node.Devices {
				if option.SupportType != supportType || !option.Operable {
					continue
				}
				fits, amount := deviceOptionFits(req, option, pressure, FitLevelRequired, true, opts)
				if !fits {
					continue
				}
				perNode[i] = append(perNode[i], candidate{option: option, amount: amount})
			}
		}
		if len(perNode[i]) > maxCards {
			maxCards = len(perNode[i])
		}
	}
	target := requiredTargetForMode(req)
	for k := 1; k <= maxCards; k++ {
		perCard := int64(0)
		if target > 0 {
			perCard = (target + int64(replicas*k) - 1) / int64(replicas*k)
		}
		usable := func(item candidate) bool {
			if item.option.SupportType == SupportTypeMemorySlice {
				return perCard == 0 || item.amount >= perCard
			}
			return true
		}
		tryNodes := [][]int{}
		if req.SupportMultiNodes {
			all := make([]int, len(nodes))
			for i := range nodes {
				all[i] = i
			}
			tryNodes = append(tryNodes, all)
		} else {
			for i := range nodes {
				tryNodes = append(tryNodes, []int{i})
			}
		}
		for _, indexes := range tryNodes {
			var picked []BindingSelection
			var total int64
			groups := 0
			for _, i := range indexes {
				var cards []candidate
				for _, item := range perNode[i] {
					if usable(item) {
						cards = append(cards, item)
					}
				}
				for len(cards) >= k && groups < replicas {
					for _, item := range cards[:k] {
						assigned := item.amount
						if item.option.SupportType == SupportTypeMemorySlice && perCard > 0 {
							assigned = perCard
						}
						picked = append(picked, selectDevice(item.option, assigned))
						total += assigned
					}
					cards = cards[k:]
					groups++
				}
			}
			if groups == replicas && (target <= 0 || total >= target) {
				return picked, true
			}
		}
	}
	return nil, false
}

func pickConsumerSelection(req Requirement, availability *AvailabilityResult, pressure PressureSnapshot) ([]BindingSelection, bool) {
	opts := allocationOptions{checkPressure: true}
	if req.PerPod == appcfg.PerPodSplit {
		return pickSplitSelection(req, availability, pressure, opts)
	}
	return pickLaunchSelection(req, availability, pressure, opts)
}

// podsOnNode counts the pods of a consumer that land on each node given its
// rows, which is what its CPU and memory demand is multiplied by.
func podsOnNode(req Requirement, rows []Allocation) map[string]int64 {
	cards := map[string]int64{}
	for _, row := range rows {
		cards[row.NodeName]++
	}
	for node, n := range cards {
		cards[node] = selectedPodsOnNode(req, int64(len(rows)), n)
	}
	return cards
}

func selectedPodsOnNode(req Requirement, totalCards, nodeCards int64) int64 {
	switch req.PerPod {
	case appcfg.PerPodSplit:
		cardsPerPod := max(1, totalCards/int64(max(req.Replicas, 1)))
		return nodeCards / cardsPerPod
	case appcfg.PerPodOne:
		return nodeCards
	default:
		// All-card and legacy selections give the chosen cards to the same Pod.
		return 1
	}
}

// withAdded returns a copy of the snapshot in which the given demand is
// already running on the node, so the next consumer is judged against what
// the previous ones leave.
func (p PressureSnapshot) withAdded(nodeName string, added AddedResources) PressureSnapshot {
	usage, ok := p.UsageByNode[nodeName]
	if !ok {
		return p
	}
	next := p
	added.Memory = max(0, added.Memory-p.retainedMemory[nodeName])
	if p.requestMemoryByNode != nil {
		next.requestMemoryByNode = maps.Clone(p.requestMemoryByNode)
		next.requestMemoryByNode[nodeName] = max(0, next.requestMemoryByNode[nodeName]-added.Memory)
	}
	next.UsageByNode = make(map[string]prometheus.NodeResourceUsage, len(p.UsageByNode))
	for k, v := range p.UsageByNode {
		next.UsageByNode[k] = v
	}
	if usage.CPUCapacity > 0 {
		usage.CPUUtilization += float64(added.CPU) / float64(usage.CPUCapacity)
	}
	usage.MemoryAvailable -= added.Memory
	usage.DiskAvailable -= added.Disk
	next.UsageByNode[nodeName] = usage
	return next
}

func cloneNodes(nodes []Node) []Node {
	out := make([]Node, len(nodes))
	for i, node := range nodes {
		out[i] = node
		out[i].Devices = make([]Device, len(node.Devices))
		for j, device := range node.Devices {
			out[i].Devices[j] = device
			out[i].Devices[j].Bindings = append([]Allocation(nil), device.Bindings...)
		}
	}
	return out
}

func restrictToNode(nodes []Node, name string) []Node {
	for _, node := range nodes {
		if node.NodeName == name {
			return []Node{node}
		}
	}
	return nil
}

type consumerPlacementError struct {
	consumer string
	reason   string
}

func (e *consumerPlacementError) Error() string {
	return fmt.Sprintf("%s %s: %s", ErrConsumerUnplaceable, e.consumer, e.reason)
}

func (e *consumerPlacementError) Unwrap() error { return ErrConsumerUnplaceable }

func placementReason(req Requirement, availability *AvailabilityResult, pressure PressureSnapshot) string {
	if availability == nil {
		return "insufficient_resources"
	}
	added := AddedResources{CPU: req.RequiredCPU, Memory: req.RequiredMemory, Disk: req.RequiredDisk}
	var pressured, unfit []string
	for _, node := range availability.Nodes {
		if dimensions := pressure.PressuredDimensions(Node{NodeName: node.NodeName}, added); len(dimensions) > 0 {
			resources := make([]string, 0, len(dimensions))
			for _, dimension := range dimensions {
				label := dimension.Resource
				if dimension.Source == PreflightReasonK8sRequest {
					label = fmt.Sprintf("memory requests need %s, only %s available", humanBytes(dimension.Required), humanBytes(dimension.Available))
				}
				resources = append(resources, label)
			}
			pressured = append(pressured, fmt.Sprintf("%s (%s)", node.NodeName, strings.Join(resources, ",")))
			continue
		}
		if node.Status != NodeStatusAvailable {
			unfit = append(unfit, fmt.Sprintf("%s (%s)", node.NodeName, node.Status))
		}
	}
	if len(pressured) == 0 {
		if req.PerPod == appcfg.PerPodSplit {
			return fmt.Sprintf("cannot give each of the %d replicas its own group of cards on one node that together hold the required GPU memory", req.Replicas)
		}
		if availability.Reason != "" {
			return availability.Reason
		}
		return "insufficient_resources"
	}
	reason := "node-pressure: insufficient resources on " + strings.Join(pressured, ", ")
	if len(unfit) > 0 {
		reason += "; no card fits on " + strings.Join(unfit, ", ")
	}
	return reason
}

// placeConsumers places every consumer in order on a working copy of the
// node view. Consumers listed in manual carry the user's own pick and are
// validated instead of picked. Either every consumer gets cards or none does.
func placeConsumers(appConfig *appcfg.ApplicationConfig, reqs []Requirement, manual map[string][]BindingSelection, nodes []Node, pressure PressureSnapshot) ([]Allocation, *BindingValidationResult, error) {
	gpuReqs := make([]Requirement, 0, len(reqs))
	for _, req := range reqs {
		if req.Mode != utils.CPUType {
			gpuReqs = append(gpuReqs, req)
		}
	}
	if len(gpuReqs) == 0 {
		return nil, nil, nil
	}
	if len(gpuReqs) > 1 && len(manual) == 0 {
		names := make([]string, 0, len(nodes))
		for _, node := range nodes {
			names = append(names, node.NodeName)
		}
		sort.Strings(names)
		for _, name := range names {
			view := restrictToNode(cloneNodes(nodes), name)
			if rows, validation, err := placeConsumersOn(appConfig, gpuReqs, nil, view, pressure); err == nil && validation == nil {
				return rows, nil, nil
			}
		}
	}
	return placeConsumersOn(appConfig, gpuReqs, manual, cloneNodes(nodes), pressure)
}

func placeConsumersOn(appConfig *appcfg.ApplicationConfig, reqs []Requirement, manual map[string][]BindingSelection, nodes []Node, pressure PressureSnapshot) ([]Allocation, *BindingValidationResult, error) {
	var out []Allocation
	for _, req := range reqs {
		pressure.retainedMemory = req.retainedMemory
		availability := listAvailableForLaunch(req, nodes, pressure)
		selections, isManual := manual[req.Consumer]
		if !isManual {
			var ok bool
			selections, ok = pickConsumerSelection(req, availability, pressure)
			if !ok {
				klog.Infof("compute: GPU consumer %s/%s/%s not placed: %s", appConfig.OwnerName, appConfig.AppName, req.Consumer, explainPlacement(req, availability, pressure))
				return nil, nil, &consumerPlacementError{consumer: req.Consumer, reason: placementReason(req, availability, pressure)}
			}
		}
		rows, validation := bindAllocations(appConfig, req, selections, nodes, pressure)
		if !validation.OK {
			if isManual {
				validation.Consumer = req.Consumer
				return nil, validation, nil
			}
			return nil, nil, &consumerPlacementError{consumer: req.Consumer, reason: validation.Code}
		}
		pressure = accountConsumerPlacement(nodes, pressure, req, rows)
		out = append(out, rows...)
	}
	return out, nil, nil
}

func accountConsumerPlacement(nodes []Node, pressure PressureSnapshot, req Requirement, rows []Allocation) PressureSnapshot {
	attachBindings(nodes, rows)
	for node, pods := range podsOnNode(req, rows) {
		pressure = pressure.withAdded(node, AddedResources{
			CPU:    req.RequiredCPU * pods,
			Memory: req.RequiredMemory * pods,
		})
	}
	return pressure
}

// Only commit automatic install bindings when the entire app fits one node.
// Cross-node placements remain valid choices for a manual resume.
func planAutomaticInstall(cfg *appcfg.ApplicationConfig, reqs []Requirement, nodes []Node, pressure PressureSnapshot) ([]Allocation, error) {
	rows, _, err := placeConsumers(cfg, reqs, nil, nodes, pressure)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.NodeName != rows[0].NodeName {
			return nil, ErrCrossNodeGPUSelection
		}
	}
	return rows, nil
}

func allocateConsumersForInstall(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig) (*Allocation, error) {
	if err := RequireConsumerAwareHAMI(ctx, c); err != nil {
		return nil, err
	}
	reqs, err := ConsumerRequirements(appConfig)
	if err != nil {
		return nil, err
	}
	pressure, err := fetchLaunchPressure(ctx)
	if err != nil {
		return nil, err
	}
	var placed []Allocation
	first, err := mutateAllocations(ctx, c, func(nodes []Node, allocations []Allocation) ([]Allocation, *Allocation, error) {
		attachBindings(nodes, withoutAppAllocations(allocations, appConfig.AppName, appConfig.OwnerName))
		rows, err := planAutomaticInstall(appConfig, reqs, nodes, pressure)
		if err != nil {
			return nil, nil, err
		}
		placed = rows
		next := replaceAppAllocationsWith(allocations, appConfig.AppName, appConfig.OwnerName, rows)
		if len(rows) == 0 {
			return next, nil, nil
		}
		return next, &rows[0], nil
	})
	if err != nil {
		return nil, err
	}
	klog.Infof("compute: app %s/%s consumers placed on %s", appConfig.OwnerName, appConfig.AppName, describeAllocations(placed))
	if err := syncHAMIBindings(ctx, c, appConfig.AppName, appConfig.OwnerName, placed); err != nil {
		return nil, err
	}
	return first, nil
}

// A planner returns a prompt instead of rows when the entire binding cannot commit.
type consumerBindingPlanner func(*appcfg.ApplicationConfig, []Requirement, map[string][]BindingSelection, []Node, PressureSnapshot) ([]Allocation, *BindingApplyResult, error)

// Resume validates only explicit selections. Compute the first missing consumer's
// choices after accounting for every supplied selection, even later names.
func planConsumerResume(cfg *appcfg.ApplicationConfig, reqs []Requirement, manual map[string][]BindingSelection, nodes []Node, pressure PressureSnapshot) ([]Allocation, *BindingApplyResult, error) {
	var pending *Requirement
	var placed []Allocation
	for _, req := range reqs {
		if req.Mode == utils.CPUType {
			continue
		}
		selections := manual[req.Consumer]
		if len(selections) == 0 {
			if pending == nil {
				pending = &req
			}
			continue
		}
		rows, check := bindAllocations(cfg, req, selections, nodes, pressure)
		if !check.OK {
			check.Consumer = req.Consumer
			prompt := unavailableBindingApplyResult(req, nodes, pressure, check)
			prompt.Consumer = req.Consumer
			return nil, prompt, nil
		}
		pressure = accountConsumerPlacement(nodes, pressure, req, rows)
		placed = append(placed, rows...)
	}
	if pending != nil {
		return nil, &BindingApplyResult{
			Status: BindingApplyStatusRequired, Consumer: pending.Consumer,
			Availability: listAvailableForLaunch(*pending, nodes, pressure),
		}, nil
	}
	return placed, nil, nil
}

// Upgrades carry forward existing choices and place newly added consumers.
func planConsumerUpgrade(cfg *appcfg.ApplicationConfig, reqs []Requirement, manual map[string][]BindingSelection, nodes []Node, pressure PressureSnapshot) ([]Allocation, *BindingApplyResult, error) {
	rows, validation, err := placeConsumers(cfg, reqs, manual, nodes, pressure)
	var placement *consumerPlacementError
	if errors.As(err, &placement) {
		return nil, &BindingApplyResult{Status: BindingApplyStatusUnavailable, Consumer: placement.consumer, Validation: invalidBinding("consumer-unplaceable:" + placement.consumer)}, nil
	}
	if validation != nil {
		return nil, &BindingApplyResult{Status: BindingApplyStatusUnavailable, Consumer: validation.Consumer, Validation: validation}, nil
	}
	return rows, nil, err
}

func applyConsumerBindings(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig, manual map[string][]BindingSelection, reqs []Requirement, dryRun bool, plan consumerBindingPlanner, readPressure func(context.Context) (PressureSnapshot, error)) (*BindingApplyResult, error) {
	if err := RequireConsumerAwareHAMI(ctx, c); err != nil {
		return nil, err
	}
	for name := range manual {
		if _, err := ConsumerRequirementFor(appConfig, name); err != nil {
			return nil, err
		}
	}
	pressure, err := readPressure(ctx)
	if err != nil {
		return nil, err
	}
	result := &BindingApplyResult{TargetApp: appConfig.AppName, TargetOwner: appConfig.OwnerName}
	var placed []Allocation
	place := func(nodes []Node, allocations []Allocation) ([]Allocation, error) {
		attachBindings(nodes, withoutAppAllocations(allocations, appConfig.AppName, appConfig.OwnerName))
		rows, prompt, err := plan(appConfig, reqs, manual, nodes, pressure)
		if err != nil {
			return nil, err
		}
		if prompt != nil {
			prompt.TargetApp, prompt.TargetOwner = appConfig.AppName, appConfig.OwnerName
			result = prompt
			return nil, errBindingUnavailable
		}
		placed = rows
		return rows, nil
	}
	if dryRun {
		nodes, err := loadNodeResources(ctx, c)
		if err != nil {
			return nil, err
		}
		allocations, err := loadAllocations(ctx, c)
		if err != nil {
			return nil, err
		}
		if _, err := place(nodes, allocations); err != nil {
			if errors.Is(err, errBindingUnavailable) {
				return result, nil
			}
			return nil, err
		}
		result.Status = BindingApplyStatusValid
		result.Validation = &BindingValidationResult{OK: true, Code: BindingValidationReasonValid}
		result.Allocations = placed
		return result, nil
	}
	if _, err := mutateAllocations(ctx, c, func(nodes []Node, allocations []Allocation) ([]Allocation, *Allocation, error) {
		rows, err := place(nodes, allocations)
		if err != nil {
			return nil, nil, err
		}
		next := replaceAppAllocationsWith(allocations, appConfig.AppName, appConfig.OwnerName, rows)
		if len(rows) == 0 {
			return next, nil, nil
		}
		return next, &rows[0], nil
	}); err != nil {
		if errors.Is(err, errBindingUnavailable) {
			return result, nil
		}
		return nil, err
	}
	if len(placed) == 0 {
		result.Status = BindingApplyStatusNotRequired
		return result, nil
	}
	klog.Infof("compute: app %s/%s consumers bound to %s on resume", appConfig.OwnerName, appConfig.AppName, describeAllocations(placed))
	if err := syncHAMIBindings(ctx, c, appConfig.AppName, appConfig.OwnerName, placed); err != nil {
		return nil, err
	}
	result.Status = BindingApplyStatusApplied
	result.Allocations = placed
	return result, nil
}

// ApplyConsumerBindings applies a resume-time binding for an app declaring
// workload accelerators.
func ApplyConsumerBindings(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig, manual map[string][]BindingSelection) (*BindingApplyResult, error) {
	return resumeConsumerBindings(ctx, c, appConfig, manual, false)
}

// ValidateConsumerBindings is the write-free counterpart of
// ApplyConsumerBindings.
func ValidateConsumerBindings(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig, manual map[string][]BindingSelection) (*BindingApplyResult, error) {
	return resumeConsumerBindings(ctx, c, appConfig, manual, true)
}

func resumeConsumerBindings(ctx context.Context, c client.Client, cfg *appcfg.ApplicationConfig, manual map[string][]BindingSelection, dryRun bool) (*BindingApplyResult, error) {
	reqs, err := ConsumerRequirements(cfg)
	if err != nil {
		return nil, err
	}
	affinities, err := readWorkloadNodeAffinity(ctx, c, cfg)
	if err != nil {
		return nil, err
	}
	for i := range reqs {
		reqs[i].requiredAffinity = append(reqs[i].requiredAffinity, affinities[reqs[i].Consumer]...)
	}
	return applyConsumerBindings(ctx, c, cfg, manual, reqs, dryRun, planConsumerResume, fetchLaunchPressure)
}

// ConsumerAvailability lists the placement options of one consumer, counting
// the cards the app's other consumers hold.
func ConsumerAvailability(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig, consumer string) (*AvailabilityResult, error) {
	req, err := ConsumerRequirementFor(appConfig, consumer)
	if err != nil {
		return nil, err
	}
	affinities, err := readWorkloadNodeAffinity(ctx, c, appConfig)
	if err != nil {
		return nil, err
	}
	req.requiredAffinity = append(req.requiredAffinity, affinities[consumer]...)
	pressure, err := fetchLaunchPressure(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := loadNodeResources(ctx, c)
	if err != nil {
		return nil, err
	}
	allocations, err := loadAllocations(ctx, c)
	if err != nil {
		return nil, err
	}
	attachBindings(nodes, withoutConsumerAllocations(allocations, appConfig.AppName, appConfig.OwnerName, req.Consumer))
	return listAvailableForLaunch(req, nodes, pressure), nil
}

// LegacyRowsFitConsumer reports whether rows written for an app declaring
// spec.accelerator can be carried over to the single consumer its new
// version declares.
func LegacyRowsFitConsumer(req Requirement, rows []Allocation) bool {
	if len(rows) == 0 {
		return false
	}
	for _, row := range rows {
		if row.Consumer != "" || row.Mode != req.Mode {
			return false
		}
	}
	if req.PerPod != appcfg.PerPodSplit {
		return true
	}
	resolved := make([]resolvedSelection, 0, len(rows))
	for _, row := range rows {
		resolved = append(resolved, resolvedSelection{node: Node{NodeName: row.NodeName}})
	}
	return validateSplitSelection(req, resolved) == nil
}

// MigrateLegacyAllocations moves the app's consumer-less rows onto the given
// consumer and rebuilds its bindings under the consumer-aware names.
func MigrateLegacyAllocations(ctx context.Context, c client.Client, appName, owner, consumer string) error {
	var migrated []Allocation
	if _, err := mutateAllocations(ctx, c, func(_ []Node, allocations []Allocation) ([]Allocation, *Allocation, error) {
		rows := appAllocations(allocations, appName, owner)
		for i := range rows {
			rows[i].Consumer = consumer
		}
		migrated = rows
		return replaceAppAllocationsWith(allocations, appName, owner, rows), nil, nil
	}); err != nil {
		return err
	}
	return syncHAMIBindings(ctx, c, appName, owner, migrated)
}

// consumerSelections maps a resume body's flat binding onto the app's only
// consumer; an app with several consumers must name them.
func consumerSelections(appConfig *appcfg.ApplicationConfig, selections []BindingSelection) (map[string][]BindingSelection, error) {
	if len(selections) == 0 {
		return nil, nil
	}
	req, err := ConsumerRequirementFor(appConfig, "")
	if err != nil {
		return nil, err
	}
	return map[string][]BindingSelection{req.Consumer: selections}, nil
}

// SelectConsumerUpgradeModes carries compatible choices over before admission checks the new demand.
func SelectConsumerUpgradeModes(ctx context.Context, c client.Client, prev, next *appcfg.ApplicationConfig) error {
	if err := RequireConsumerAwareHAMI(ctx, c); err != nil {
		return err
	}
	consumers := next.GPUConsumers()
	carried := map[string]string{}
	for _, consumer := range consumers {
		if mode := prev.SelectedGpuTypes[consumer.Name]; mode != "" && consumerDeclaresMode(consumer, mode) {
			carried[consumer.Name] = mode
		}
	}
	if !prev.HasGPUConsumers() && len(consumers) == 1 && consumerDeclaresMode(consumers[0], prev.SelectedGpuType) {
		carried[consumers[0].Name] = prev.SelectedGpuType
	}
	chosen, pending, err := AutoSelectConsumerModes(ctx, c, next, carried)
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		return fmt.Errorf("choose a compute mode for GPU consumers %v before upgrading", pending)
	}
	next.SelectedGpuTypes = chosen
	return nil
}

// ReconcileConsumerUpgradeBindings migrates or re-places existing allocations after admission.
func ReconcileConsumerUpgradeBindings(ctx context.Context, c client.Client, pods client.Reader, prev, next *appcfg.ApplicationConfig, dryRun bool) error {
	reqs, err := ConsumerRequirements(next)
	if err != nil {
		return err
	}
	rows, err := FindAllocationsForApp(ctx, c, next.AppName, next.OwnerName)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	var gpuReqs []Requirement
	for _, req := range reqs {
		if req.Mode != utils.CPUType {
			gpuReqs = append(gpuReqs, req)
		}
	}
	if len(gpuReqs) == 1 && LegacyRowsFitConsumer(gpuReqs[0], rows) {
		if dryRun {
			return nil
		}
		klog.Infof("compute: app %s/%s rows move to GPU consumer %s on upgrade", next.OwnerName, next.AppName, gpuReqs[0].Consumer)
		return MigrateLegacyAllocations(ctx, c, next.AppName, next.OwnerName, gpuReqs[0].Consumer)
	}
	manual, unchanged := retainedConsumerSelections(gpuReqs, rows)
	if unchanged {
		return nil
	}
	if nodememory.Enabled(ctx) {
		if err := setRetainedConsumerMemory(ctx, pods, prev, reqs, manual, next.GPUUpgradeSurge); err != nil {
			return err
		}
	}
	// Only the incremental demand of a live, retained consumer is added to the snapshot.
	result, err := applyConsumerBindings(ctx, c, next, manual, reqs, dryRun, planConsumerUpgrade, FetchPressureSnapshot)
	if err != nil {
		return err
	}
	if result.Status == BindingApplyStatusUnavailable {
		code := ""
		if result.Validation != nil {
			code = result.Validation.Code
		}
		return fmt.Errorf("the upgraded GPU consumers cannot be placed: %s", code)
	}
	return nil
}

// RetainedConsumerReplan limits overlap analysis to upgrades that run placement
// and can actually reuse a running consumer.
func RetainedConsumerReplan(ctx context.Context, c client.Client, cfg *appcfg.ApplicationConfig) (map[string][]BindingSelection, error) {
	rows, err := FindAllocationsForApp(ctx, c, cfg.AppName, cfg.OwnerName)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	reqs, err := ConsumerRequirements(cfg)
	if err != nil {
		return nil, err
	}
	var gpuReqs []Requirement
	for _, r := range reqs {
		if r.Mode != utils.CPUType {
			gpuReqs = append(gpuReqs, r)
		}
	}
	manual, unchanged := retainedConsumerSelections(gpuReqs, rows)
	if unchanged {
		return nil, nil
	}
	return manual, nil
}

func retainedConsumerSelections(gpuReqs []Requirement, rows []Allocation) (map[string][]BindingSelection, bool) {
	manual := map[string][]BindingSelection{}
	for _, req := range gpuReqs {
		var selections []BindingSelection
		for _, row := range rows {
			if row.Consumer == req.Consumer && row.Mode == req.Mode {
				selections = append(selections, BindingSelection{NodeName: row.NodeName, DeviceID: row.DeviceID, Memory: row.Memory})
			}
		}
		if len(selections) > 0 {
			manual[req.Consumer] = selections
		}
	}
	return manual, len(manual) == len(gpuReqs) && len(rows) == countSelections(manual)
}

// Reuse only running Pods of the same owner, consumer, mode and bound node.
// A stale allocation or a Pod still waiting to start provides no credit.
func setRetainedConsumerMemory(ctx context.Context, reader client.Reader, prev *appcfg.ApplicationConfig, reqs []Requirement, manual map[string][]BindingSelection, surge map[string]int32) error {
	if prev == nil || len(manual) == 0 {
		return nil
	}
	old, err := ConsumerRequirements(prev)
	if err != nil {
		return err
	}
	var pods corev1.PodList
	if err := reader.List(ctx, &pods, client.InNamespace(prev.Namespace), client.MatchingLabels{
		constants.ApplicationNameLabel: prev.AppName, constants.ApplicationOwnerLabel: prev.OwnerName,
	}); err != nil {
		return err
	}
	oldByName := map[string]Requirement{}
	for _, r := range old {
		oldByName[r.Consumer] = r
	}
	for i := range reqs {
		r := &reqs[i]
		previous := oldByName[r.Consumer]
		if r.Mode != previous.Mode || previous.RequiredMemory <= 0 {
			continue
		}
		bound := manual[r.Consumer]
		cards := map[string]int64{}
		for _, s := range bound {
			cards[s.NodeName]++
		}
		running := map[string]int64{}
		for _, p := range pods.Items {
			n := p.Spec.NodeName
			if cards[n] > 0 && n != "" && p.DeletionTimestamp == nil && p.Status.Phase == corev1.PodRunning && p.Labels[constants.AppGPUConsumerLabel] == r.Consumer {
				running[n]++
			}
		}
		r.retainedMemory = map[string]int64{}
		for n, live := range running {
			desired := selectedPodsOnNode(*r, int64(len(bound)), cards[n])
			overlap := min(int64(surge[r.Consumer]), live, desired)
			if live > math.MaxInt64/previous.RequiredMemory || (r.RequiredMemory > 0 && desired > math.MaxInt64/r.RequiredMemory) {
				return errors.New("retained consumer memory overflows")
			}
			// A rolling replacement can start before the corresponding old Pod exits.
			r.retainedMemory[n] = min((live-overlap)*previous.RequiredMemory, (desired-overlap)*r.RequiredMemory)
		}
	}

	return nil
}

func countSelections(manual map[string][]BindingSelection) int {
	n := 0
	for _, selections := range manual {
		n += len(selections)
	}
	return n
}
