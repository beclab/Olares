package compute

import (
	"context"
	"fmt"
	"math/rand"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func BuildInstallComputePlan(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig) ([]ModePlanResult, error) {
	targetConfig, manage, err := resolveComputeTarget(ctx, c, appConfig, false)
	if err != nil {
		return nil, err
	}
	if !manage {
		return []ModePlanResult{{ComputeType: utils.CPUType, Status: StatusInstallable}}, nil
	}
	nodes, err := FetchNodeComputeAllocations(ctx, c)
	if err != nil {
		return nil, err
	}

	return calculateInstallComputePlan(targetConfig, nodes), nil
}

func calculateInstallComputePlan(appConfig *appcfg.ApplicationConfig, nodes []Node) []ModePlanResult {
	modes := appConfig.ComputeResourceModes()
	items := make([]ModePlanResult, 0, len(modes))
	for _, mode := range modes {
		req := RequirementFromMode(mode)
		if mode.Mode == appConfig.SelectedGpuType {
			req.requiredAffinity = compileNodeSelectors(appConfig.GPUNodeSelectors[""])
		}
		result := EvaluateInstallMode(req, nodes)
		items = append(items, result)
	}
	return items
}

func AppInstallable(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig) (bool, error) {
	if appConfig.HasGPUConsumers() {
		if err := consumersInstallable(ctx, c, appConfig); err != nil {
			return false, err
		}
		return true, nil
	}
	plan, err := BuildInstallComputePlan(ctx, c, appConfig)
	if err != nil {
		return false, err
	}
	for _, result := range plan {
		if result.ComputeType == appConfig.SelectedGpuType && result.Status == StatusInstallable {
			return true, nil
		}
	}
	return false, nil
}

func AllocateForInstall(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig) (*Allocation, error) {
	targetConfig, manage, err := resolveComputeTarget(ctx, c, appConfig, false)
	if err != nil {
		return nil, err
	}
	if !manage {
		// Not a failure: the app shares another user's server, which owns the
		// card. Logged because from the outside it looks the same as an app
		// that was supposed to get a card and silently didn't.
		klog.Infof("compute: app %s/%s gets no card of its own, its compute lives on the shared server it consumes",
			appConfig.OwnerName, appConfig.AppName)
		return nil, DeleteAllocationsForApp(ctx, c, appConfig.AppName, appConfig.OwnerName)
	}
	appConfig = targetConfig
	if appConfig.HasGPUConsumers() {
		return allocateConsumersForInstall(ctx, c, appConfig)
	}
	req, ok := SelectedRequirement(appConfig)
	if !ok {
		return nil, fmt.Errorf("compute type %s not found in application resources", appConfig.SelectedGpuType)
	}
	if req.Mode == utils.CPUType {
		klog.Infof("compute: app %s/%s runs in cpu mode, so no card is bound",
			appConfig.OwnerName, appConfig.AppName)
		return nil, DeleteAllocationsForApp(ctx, c, appConfig.AppName, appConfig.OwnerName)
	}
	pressure, err := fetchLaunchPressure(ctx)
	if err != nil {
		return nil, err
	}
	var pickedAllocations []Allocation
	allocation, err := mutateAllocations(ctx, c, func(nodes []Node, allocations []Allocation) ([]Allocation, *Allocation, error) {
		attachBindings(nodes, withoutAppAllocations(allocations, appConfig.AppName, appConfig.OwnerName))
		// Same first step as resume: classify every node and device against
		// the app's requirement. Where resume hands that view to the user,
		// install picks from it here and then runs the pick through resume's
		// own validation so an automatic placement can't bypass a rule a
		// manual one has to satisfy.
		availability := listAvailableForLaunch(req, nodes, pressure)
		selections, ok := pickLaunchSelection(req, availability, pressure, allocationOptions{checkPressure: true})
		if !ok {
			// The install is about to fail with a one-line error, so spell out
			// the whole candidate set here: this is the only record of which
			// cards existed and what disqualified each one.
			klog.Infof("compute: no card could be picked for app %s/%s, %s: %s",
				appConfig.OwnerName, appConfig.AppName, describeRequirement(req),
				explainPlacement(req, availability, pressure))
			return nil, nil, fmt.Errorf("no available compute resource for type %s", req.Mode)
		}
		picked, validation := bindAllocations(appConfig, req, selections, nodes, pressure)
		if !validation.OK {
			// The picker and this validation read the same view, so a rejection
			// here means the two disagree — worth the full dump.
			klog.Infof("compute: the card picked for app %s/%s was refused by validation (%s), picked=%s: %s",
				appConfig.OwnerName, appConfig.AppName, validation.Code,
				describeSelections(selections), explainPlacement(req, availability, pressure))
			return nil, nil, fmt.Errorf("no available compute resource for type %s: %s", req.Mode, validation.Code)
		}
		pickedAllocations = picked
		next := replaceAppAllocations(allocations, picked)
		return next, &picked[0], nil
	})
	if err != nil {
		return nil, err
	}
	// Logged out here, not inside the mutation: that closure is replayed on a
	// write conflict, so a line printed there could announce a placement that
	// was then rolled back and re-picked.
	klog.Infof("compute: app %s/%s placed on %s, %s",
		appConfig.OwnerName, appConfig.AppName, describeAllocations(pickedAllocations), describeRequirement(req))
	if err := syncHAMIBindings(ctx, c, appConfig.AppName, appConfig.OwnerName, pickedAllocations); err != nil {
		return nil, err
	}
	return allocation, nil
}

func RequirementFromMode(mode appcfg.ResourceMode) Requirement {
	source := &mode.ResourceRequirement
	reqCPU := parseQuantityMilli(source.RequiredCPU)
	reqGPU := parseQuantityBytes(source.RequiredGPU)
	limGPU := parseQuantityBytes(source.LimitedGPU)
	if limGPU == 0 {
		limGPU = reqGPU
	}
	reqMem := parseQuantityBytes(source.RequiredMemory)
	limMem := parseQuantityBytes(source.LimitedMemory)
	if limMem == 0 {
		limMem = reqMem
	}
	reqDisk := parseQuantityBytes(source.RequiredDisk)
	multiCard := CapabilityFor(mode.Mode).MultiCard
	supportMultiNodes := multiCard && mode.SupportMultiNodes
	supportMultiCards := multiCard && (mode.SupportMultiCards || supportMultiNodes)
	return Requirement{
		Mode:              mode.Mode,
		RequiredCPU:       reqCPU,
		RequiredGPU:       reqGPU,
		LimitedGPU:        limGPU,
		RequiredMemory:    reqMem,
		LimitedMemory:     limMem,
		RequiredDisk:      reqDisk,
		SupportMultiCards: supportMultiCards,
		SupportMultiNodes: supportMultiNodes,
	}
}

func SelectedRequirement(appConfig *appcfg.ApplicationConfig) (Requirement, bool) {
	if appConfig == nil {
		return Requirement{}, false
	}
	mode, ok := appConfig.SelectedResourceMode()
	if !ok {
		return Requirement{}, false
	}
	req := RequirementFromMode(mode)
	req.requiredAffinity = compileNodeSelectors(appConfig.GPUNodeSelectors[""])
	return req, true
}

func EvaluateInstallMode(req Requirement, nodes []Node) ModePlanResult {
	if req.Mode == utils.CPUType {
		return evaluateCPUInstallMode(req, nodes)
	}
	matching := matchingNodes(req.Mode, nodes)
	matching = slices.DeleteFunc(matching, func(n Node) bool { return !req.requiredAffinity.matches(n) })
	if len(matching) == 0 {
		return ModePlanResult{ComputeType: req.Mode, Status: StatusNoMatchingNode, Reason: "no_matching_node"}
	}

	if installCapacityFits(req, matching) {
		return ModePlanResult{ComputeType: req.Mode, Status: StatusInstallable}
	}

	return ModePlanResult{ComputeType: req.Mode, Status: StatusInsufficientResources, Reason: "insufficient_resources"}
}

// matchingNodes returns the nodes that support `mode`, each projected onto that
// single mode (Devices filtered to the mode) so the device-centric helpers only
// ever see the relevant devices of a multi-mode node.
func matchingNodes(mode string, nodes []Node) []Node {
	out := make([]Node, 0)
	for _, node := range nodes {
		if node.SupportsMode(mode) {
			out = append(out, node.viewForMode(mode))
		}
	}
	return out
}

func PickAllocations(appConfig *appcfg.ApplicationConfig, req Requirement, nodes []Node, pressure PressureSnapshot) ([]Allocation, bool) {
	return pickAllocations(appConfig, req, nodes, pressure, allocationOptions{checkPressure: true})
}

type allocationOptions struct {
	checkPressure bool
	deterministic bool
	pressureAdded *AddedResources
}

// pickAllocations places an app automatically: it builds the availability view
// resume would show the user, picks a binding out of it, and turns that binding
// into allocation rows through the same resolve/build path resume uses for a
// manually submitted one.
func pickAllocations(appConfig *appcfg.ApplicationConfig, req Requirement, nodes []Node, pressure PressureSnapshot, pressureOptions allocationOptions) ([]Allocation, bool) {
	availability := listAvailableForLaunchWithOptions(req, nodes, pressure, pressureOptions)
	selections, ok := pickLaunchSelection(req, availability, pressure, pressureOptions)
	if !ok {
		return nil, false
	}
	resolved, err := resolveSelection(selections, nodes)
	if err != nil {
		return nil, false
	}
	allocations := allocationsFromResolvedSelection(appConfig, req, resolved)
	if len(allocations) == 0 {
		return nil, false
	}
	return allocations, true
}

// pickLaunchSelection auto-picks a compute binding out of the availability view
// that resume hands to the user for a manual pick. Install runs this instead of
// prompting, so both flows choose among exactly the same devices, ranked the
// same way: the best fit level first (an app that fits its limit is placed
// before one that only fits its request), then whole cards before shared ones,
// then at random among the remaining ties to spread load across the cluster.
func pickLaunchSelection(req Requirement, availability *AvailabilityResult, pressure PressureSnapshot, opts allocationOptions) ([]BindingSelection, bool) {
	if availability == nil || req.Mode == utils.CPUType {
		return nil, false
	}
	selections, ok := pickWithinScope(req, availability, pressure, opts)
	if !ok {
		// Deliberately terse: listAvailableForLaunchWithOptions has just logged
		// the full candidate set at the same verbosity, so repeating it here
		// would only double the volume. What it cannot say is that the pick
		// then failed — which happens even when the view reports schedulable,
		// because node status ignores pressure for multi-card modes while the fit check
		// applies it. V(2) rather than Info because preflight runs this against
		// a simulated cluster and treats a failed pick as a normal answer; the
		// callers for which it really is a failure log it themselves.
		klog.V(2).Infof("compute: no card picked for %s out of %d candidate node(s)",
			describeRequirement(req), len(availability.Nodes))
	}
	return selections, ok
}

func pickWithinScope(req Requirement, availability *AvailabilityResult, pressure PressureSnapshot, opts allocationOptions) ([]BindingSelection, bool) {
	switch availability.Scope {
	case AvailabilityScopeCrossNode:
		return pickAggregateSelection(req, availability.Nodes, pressure, opts, true)
	case AvailabilityScopeSingleNode:
		return pickAggregateSelection(req, availability.Nodes, pressure, opts, false)
	default:
		return pickSingleSelection(req, availability.Nodes, pressure, opts)
	}
}

func evaluateCPUInstallMode(req Requirement, nodes []Node) ModePlanResult {
	for _, node := range nodes {
		if node.allocatableMemory >= req.RequiredMemory {
			return ModePlanResult{ComputeType: utils.CPUType, Status: StatusInstallable}
		}
	}
	return ModePlanResult{ComputeType: utils.CPUType, Status: StatusInsufficientResources, Reason: "insufficient_resources"}
}

func installCapacityFits(req Requirement, nodes []Node) bool {
	multiCard := CapabilityFor(req.Mode).MultiCard
	if multiCard && req.SupportMultiNodes {
		var total int64
		for _, node := range nodes {
			for _, device := range node.Devices {
				total += device.Memory
			}
		}
		return total >= req.RequiredGPU
	}
	if multiCard && req.SupportMultiCards {
		for _, node := range nodes {
			var total int64
			for _, device := range node.Devices {
				total += device.Memory
			}
			if total >= req.RequiredGPU {
				return true
			}
		}
		return false
	}
	// Every remaining mode is scheduled one device at a time, but a node can
	// still expose several of them (nvidia cards, nvidia-gb10 cards, discrete
	// Intel GPUs), so every device gets a look rather than just the first.
	target := requiredTargetForMode(req)
	for _, node := range nodes {
		for _, device := range node.Devices {
			if device.Memory >= target {
				return true
			}
		}
	}
	return false
}

// pickSingleSelection places the app on one device, which is the unit of
// scheduling unless the request aggregates cards (aggregatesCards).
func pickSingleSelection(req Requirement, nodes []NodeOption, pressure PressureSnapshot, opts allocationOptions) ([]BindingSelection, bool) {
	for _, level := range []string{FitLevelLimit, FitLevelRequired} {
		target := requiredTargetForMode(req)
		if CapabilityFor(req.Mode).DedicatedVRAM {
			target = targetForMode(req, level)
		}
		for _, supportType := range supportTypeOrder(req.Mode) {
			candidates := make([]BindingSelection, 0)
			for _, node := range nodes {
				for _, option := range node.Devices {
					if option.SupportType != supportType || !option.Operable {
						continue
					}
					if fits, _ := deviceOptionFits(req, option, pressure, level, false, opts); !fits {
						continue
					}
					candidates = append(candidates, selectDevice(option, target))
				}
			}
			if len(candidates) > 0 {
				if opts.deterministic {
					return []BindingSelection{candidates[0]}, true
				}
				return []BindingSelection{candidates[rand.Intn(len(candidates))]}, true
			}
		}
	}
	return nil, false
}

// pickAggregateSelection places a multi-card app across several cards,
// either within a single node or — when the app declares multi-node support —
// across the whole cluster.
func pickAggregateSelection(req Requirement, nodes []NodeOption, pressure PressureSnapshot, opts allocationOptions, crossNode bool) ([]BindingSelection, bool) {
	for _, level := range []string{FitLevelLimit, FitLevelRequired} {
		target := targetGPU(req, level)
		if target <= 0 {
			continue
		}
		if crossNode {
			if picked, ok := collectDevicesForTarget(req, nodes, pressure, opts, level, target, req.RequiredGPU); ok {
				return picked, true
			}
			continue
		}
		for _, node := range nodes {
			if picked, ok := collectDevicesForTarget(req, []NodeOption{node}, pressure, opts, level, target, req.RequiredGPU); ok {
				return picked, true
			}
		}
	}
	return nil, false
}

func collectDevicesForTarget(req Requirement, nodes []NodeOption, pressure PressureSnapshot, opts allocationOptions, level string, target, allocationTarget int64) ([]BindingSelection, bool) {
	fitRemaining := target
	allocationRemaining := allocationTarget
	var out []BindingSelection
	for _, supportType := range supportTypeOrder(req.Mode) {
		for _, node := range nodes {
			for _, option := range node.Devices {
				if option.SupportType != supportType || !option.Operable {
					continue
				}
				fits, amount := deviceOptionFits(req, option, pressure, level, true, opts)
				if !fits || amount <= 0 {
					continue
				}
				if allocationRemaining > 0 {
					assigned := minInt64(amount, allocationRemaining)
					out = append(out, selectDevice(option, assigned))
					allocationRemaining -= assigned
				}
				fitRemaining -= amount
				if fitRemaining <= 0 {
					return out, true
				}
			}
		}
	}
	return nil, false
}

// selectDevice records a picked device as the same BindingSelection the resume
// frontend submits. `assigned` only reaches the allocation for memory-slice
// cards, where the binding carves out an explicit slice; whole-card placements
// ignore it. A non-positive amount means the app declared no concrete demand
// for this mode, so it takes whatever the card has free.
func selectDevice(option DeviceOption, assigned int64) BindingSelection {
	if assigned <= 0 {
		assigned = option.Available
	}
	return BindingSelection{NodeName: option.NodeName, DeviceID: option.DeviceID, Memory: assigned}
}

func deviceOptionFits(req Requirement, option DeviceOption, pressure PressureSnapshot, level string, allowPartial bool, opts allocationOptions) (bool, int64) {
	node, device := option.asNodeDevice(req.Mode)
	return deviceFitsLevelWithPressure(req, node, device, pressure, level, allowPartial, opts)
}

func deviceFitsLevelWithPressure(req Requirement, node Node, device Device, pressure PressureSnapshot, level string, allowPartial bool, pressureOptions allocationOptions) (bool, int64) {
	if device.Health != "" && device.Health != deviceHealthYes {
		return false, 0
	}
	required := targetForMode(req, level)
	if required <= 0 {
		if !pressureOptions.checkPressure {
			return true, 0
		}
		return !pressure.WouldPressure(node, levelAddedResources(req, level, pressureOptions)), 0
	}
	available := deviceAvailableMemory(device)
	if available <= 0 {
		return false, 0
	}
	if available < required && !(allowPartial && CapabilityFor(req.Mode).MultiCard) {
		return false, available
	}
	if allocationWouldPressure(req, node, pressure, level, pressureOptions) {
		return false, available
	}
	return true, available
}

// allocationWouldPressure reports whether placing the app on this node would
// push it past the pressure threshold. It deliberately does not look at the
// candidate device: an app's declared memory already covers the VRAM that a
// unified-memory card swaps into host memory, so the projection is the same
// whichever card is picked.
func allocationWouldPressure(req Requirement, node Node, pressure PressureSnapshot, level string, options allocationOptions) bool {
	if !options.checkPressure {
		return false
	}
	return pressure.WouldPressure(node, levelAddedResources(req, level, options))
}

func levelAddedResources(req Requirement, level string, options allocationOptions) AddedResources {
	if options.pressureAdded != nil {
		return *options.pressureAdded
	}
	return AddedResources{
		CPU:    req.RequiredCPU,
		Memory: levelMemory(req, level),
		Disk:   req.RequiredDisk,
	}
}

// targetForMode is the amount of device memory the app needs from a single
// device at the given fit level. DedicatedVRAM modes are sized by the
// manifest's GPU-memory quota, which is the only
// quantity that describes their separate memory pool; the unified-memory modes
// have no such quota and are sized by the pod memory request, which for them
// covers the VRAM too because it is the same RAM.
//
// A dedicated-VRAM app may still land here with a zero target: the quota is
// only mandatory for manifests that declare the mode under spec.resources, and
// an auto-resource sentinel resolves to zero whenever the chart carries no
// nvidia.com/gpumem. A zero target means "no declared demand" and lets the app
// take whatever the device has free, so it must not be read as "needs nothing
// and fits anywhere" — see the Exclusive guard in
// validateResolvedBindingSelection.
func targetForMode(req Requirement, level string) int64 {
	if CapabilityFor(req.Mode).DedicatedVRAM {
		return targetGPU(req, level)
	}
	return levelMemory(req, level)
}

func requiredTargetForMode(req Requirement) int64 {
	if CapabilityFor(req.Mode).DedicatedVRAM {
		return req.RequiredGPU
	}
	return req.RequiredMemory
}

func targetGPU(req Requirement, level string) int64 {
	if level == FitLevelLimit && req.LimitedGPU > 0 {
		return req.LimitedGPU
	}
	return req.RequiredGPU
}

func levelMemory(req Requirement, level string) int64 {
	if level == FitLevelLimit && req.LimitedMemory > 0 {
		return req.LimitedMemory
	}
	return req.RequiredMemory
}

func buildAllocation(appConfig *appcfg.ApplicationConfig, req Requirement, node Node, device Device, memory int64) Allocation {
	// On an Exclusive / TimeSlice device the pod has access to the entire
	// card (Exclusive: solo binding; TimeSlice: full memory during the
	// pod's time slice). Recording a per-pod memory amount here would
	// cap the pod via the HAMI binding's spec.memory annotation, even
	// though no slicing is happening. Persist 0 so createHAMIBinding
	// omits spec.memory and HAMI treats the pod as unrestricted. The
	// scheduler's accounting (deviceAvailableMemory / remainingMemory)
	// never reads Allocation.Memory for these devices, so this is safe.
	//
	// The discrete AMD/Intel cards are Exclusive-only and build no HAMI
	// binding at all, so for them the 0 is purely the allocation ledger
	// saying "this app holds the whole card" — which is the only thing it
	// could truthfully say, since exclusive-already-bound refuses every
	// further binding whatever the app's quota.
	if isWholeCardSupportType(device.SupportType) {
		memory = 0
	}
	return Allocation{
		AppID:    appConfig.AppID,
		AppName:  appConfig.AppName,
		Owner:    appConfig.OwnerName,
		Mode:     req.Mode,
		NodeName: node.NodeName,
		DeviceID: device.ID,
		Memory:   memory,
		Consumer: req.Consumer,
	}
}

// isWholeCardSupportType reports whether binding a pod to a device with this
// support type grants it the entire card: Exclusive (solo binding) or TimeSlice
// (full memory during the pod's slice). buildAllocation records Memory=0 for
// these, and they are always one-binding-per-card, so allocation distribution
// must emit a separate binding for every selected card instead of folding
// several of them into a single shared VRAM budget.
//
// The support type answers this on its own, for every mode — which is why the
// mode is no longer a parameter. Gating it on nvidia left the discrete
// AMD/Intel cards in a state no branch of allocationsFromResolvedSelection
// covered: AvailableSupportTypes makes them Exclusive-only, requiredTargetForMode
// judges them against a GPU-memory quota, and an app that declares no quota
// therefore has a zero target with the whole-card branch closed to it. Its card
// was dropped from its own binding as "nothing left to allocate", which reached
// the user as empty-compute-binding on resume.
func isWholeCardSupportType(supportType string) bool {
	return supportType == SupportTypeExclusive || supportType == SupportTypeTimeSlice
}

// supportTypeOrder is the order in which the picker tries devices by support
// type: whole-device placement first, then a memory slice, then a time slice
// for the modes that offer one. Exclusive and MemorySlice are listed for every
// mode because the order only ranks devices; a type no device carries matches
// nothing.
func supportTypeOrder(mode string) []string {
	order := []string{SupportTypeExclusive, SupportTypeMemorySlice}
	if slices.Contains(CapabilityFor(mode).SupportTypes, SupportTypeTimeSlice) {
		order = append(order, SupportTypeTimeSlice)
	}
	return order
}

func deviceAvailableMemory(device Device) int64 {
	switch device.SupportType {
	case SupportTypeExclusive:
		if len(device.Bindings) > 0 {
			return 0
		}
		return device.Memory
	case SupportTypeMemorySlice:
		return remainingMemory(device)
	case SupportTypeTimeSlice:
		return device.Memory
	default:
		return device.Memory
	}
}

// remainingMemory is the quota a new memory-slice binding can still get, after
// the reserve of every existing binding and of the new one.
func remainingMemory(device Device) int64 {
	remaining := device.Memory - CapabilityFor(device.Mode).MemorySliceReserve - bindingsReserve(device)
	for _, binding := range device.Bindings {
		remaining -= binding.Memory
	}
	if remaining < 0 {
		return 0
	}
	return remaining
}

// bindingsReserve is the reserve the existing bindings of a memory-slice
// device hold on top of their quotas.
func bindingsReserve(device Device) int64 {
	if device.SupportType != SupportTypeMemorySlice {
		return 0
	}
	return CapabilityFor(device.Mode).MemorySliceReserve * int64(len(device.Bindings))
}

func replaceAppAllocations(allocations []Allocation, replacements []Allocation) []Allocation {
	if len(replacements) == 0 {
		return allocations
	}
	appName := replacements[0].AppName
	owner := replacements[0].Owner
	next := make([]Allocation, 0, len(allocations)+len(replacements))
	for _, existing := range allocations {
		if existing.AppName == appName && existing.Owner == owner {
			continue
		}
		next = append(next, existing)
	}
	return append(next, replacements...)
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func parseQuantityBytes(value string) int64 {
	// The auto-compute sentinel means the value is resolved from the rendered
	// chart at install time. Until the install handler backfills it, treat it
	// as 0 ("no constraint") so the install-time mode feasibility gate only
	// checks architecture / mode matching for this field, not its capacity.
	if value == "" || appcfg.IsAutoResource(value) {
		return 0
	}
	q, err := resource.ParseQuantity(value)
	if err != nil {
		return 0
	}
	return q.Value()
}

func parseQuantityMilli(value string) int64 {
	if value == "" || appcfg.IsAutoResource(value) {
		return 0
	}
	q, err := resource.ParseQuantity(value)
	if err != nil {
		return 0
	}
	return q.MilliValue()
}
