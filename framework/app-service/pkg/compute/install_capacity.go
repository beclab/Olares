package compute

import (
	"context"
	"fmt"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
)

// A manual install only needs a witness that the app could resume on empty
// cards. No placement or quota chosen here is persisted.
func checkManualInstallCapacity(ctx context.Context, app *appcfg.ApplicationConfig, reqs []Requirement, nodes []Node) error {
	byMode := make(map[string][]Requirement)
	var modes []string
	for _, req := range reqs {
		if plan := EvaluateInstallMode(req, nodes); plan.Status != StatusInstallable {
			return &consumerPlacementError{consumer: req.Consumer, reason: plan.Reason}
		}
		if req.Mode != utils.CPUType {
			if _, ok := byMode[req.Mode]; !ok {
				modes = append(modes, req.Mode)
			}
			byMode[req.Mode] = append(byMode[req.Mode], req)
		}
	}
	for _, mode := range modes {
		if err := ctx.Err(); err != nil {
			return err
		}
		group := byMode[mode]
		// The normal picker already finds a valid plan in most cases. Its
		// failure is inconclusive: an earlier consumer may have taken the
		// only card that a later consumer can use.
		if _, _, err := placeConsumers(app, group, nil, nodes, PressureSnapshot{}); err == nil {
			continue
		}
		var cards []resolvedSelection
		for _, node := range matchingNodes(mode, nodes) {
			for _, dev := range node.Devices {
				if (dev.Health != "" && dev.Health != deviceHealthYes) || dev.Memory <= 0 {
					continue
				}
				cards = append(cards, resolvedSelection{node: node, device: dev, memory: deviceAvailableMemory(dev)})
			}
		}
		search := installCapacitySearch{reqs: group, cards: cards}
		if err := search.checkTotals(); err != nil {
			return err
		}
		if !search.place(ctx, nil) {
			if err := ctx.Err(); err != nil {
				return err
			}
			return &consumerPlacementError{consumer: group[search.deepest].Consumer, reason: "no joint placement satisfies card sharing, memory and node constraints"}
		}
	}
	return nil
}

type installCapacitySearch struct {
	reqs    []Requirement
	cards   []resolvedSelection
	deepest int
}

// Rule out shortages even under the most permissive topology before searching
// combinations. Time slices can contribute their full capacity to each user.
func (s *installCapacitySearch) checkTotals() error {
	var pooled, reusable int64
	onlyExclusive := true
	for _, card := range s.cards {
		if card.device.SupportType == SupportTypeTimeSlice {
			reusable += card.device.Memory
		} else {
			pooled += card.device.Memory
		}
		onlyExclusive = onlyExclusive && card.device.SupportType == SupportTypeExclusive
	}
	slots := len(s.cards)
	for _, req := range s.reqs {
		pooled -= max(0, requiredTargetForMode(req)-reusable)
		if req.PerPod == appcfg.PerPodSplit {
			slots -= int(req.Replicas)
		} else {
			slots--
		}
		if onlyExclusive && slots < 0 {
			return &consumerPlacementError{consumer: req.Consumer, reason: fmt.Sprintf("consumers need %d exclusive cards, only %d available", len(s.cards)-slots, len(s.cards))}
		}
		if pooled < 0 {
			return &consumerPlacementError{consumer: req.Consumer, reason: "combined GPU memory requests exceed card capacity by " + humanBytes(-pooled)}
		}
	}
	return nil
}

// Try a different set of cards when the current choice leaves no placement
// for a subsequent consumer. Cards within a set are unordered.
func (s *installCapacitySearch) place(ctx context.Context, sets [][]int) bool {
	if len(sets) == len(s.reqs) {
		return true
	}
	s.deepest = max(s.deepest, len(sets))
	req := s.reqs[len(sets)]
	step := 1
	if req.PerPod == appcfg.PerPodSplit {
		step = int(req.Replicas)
		if step < 1 {
			return false
		}
	}
	// Exclude already claimed whole cards before enumerating combinations.
	claimed := make([]bool, len(s.cards))
	for _, set := range sets {
		for _, idx := range set {
			if s.cards[idx].device.SupportType == SupportTypeExclusive {
				claimed[idx] = true
			}
		}
	}
	var available []int
	for idx := range s.cards {
		if !claimed[idx] {
			available = append(available, idx)
		}
	}
	limit := len(available)
	if !req.SupportMultiCards {
		limit = min(limit, 1)
	}
	var pick func(start, count int, chosen []int) bool
	pick = func(start, count int, chosen []int) bool {
		if ctx.Err() != nil {
			return false
		}
		if count == 0 {
			items := make([]resolvedSelection, len(chosen))
			for i, card := range chosen {
				items[i] = s.cards[card]
			}
			if !validateResolvedBindingSelection(req, items, PressureSnapshot{}).OK {
				return false
			}
			next := append(sets, chosen)
			return s.quotasFit(next) && s.place(ctx, next)
		}
		for pos := start; pos <= len(available)-count; pos++ {
			card := available[pos]
			if pos > start && s.interchangeable(available[pos-1], card, sets) {
				continue
			}
			if !req.SupportMultiNodes && len(chosen) > 0 && s.cards[card].node.NodeName != s.cards[chosen[0]].node.NodeName {
				continue
			}
			if pick(pos+1, count-1, append(chosen, card)) {
				return true
			}
		}
		return false
	}
	for size := step; size <= limit; size += step {
		if ctx.Err() != nil {
			return false
		}
		if pick(0, size, nil) {
			return true
		}
	}
	return false
}

// Swapping two identical cards on the same node only gives a new plan if
// earlier consumers selected them differently.
func (s *installCapacitySearch) interchangeable(a, b int, sets [][]int) bool {
	x, y := s.cards[a], s.cards[b]
	if x.node.NodeName != y.node.NodeName || x.device.Memory != y.device.Memory || x.device.SupportType != y.device.SupportType {
		return false
	}
	for _, set := range sets {
		if slices.Contains(set, a) != slices.Contains(set, b) {
			return false
		}
	}
	return true
}

// Check capacity for the selected sets. Whole cards contribute their full
// memory. Each selected slice needs a positive quota and its runtime reserve;
// the rest of the consumer's minimum can be distributed among its slices.
func (s *installCapacitySearch) quotasFit(sets [][]int) bool {
	free := make([]int64, len(s.cards))
	for i, card := range s.cards {
		free[i] = card.device.Memory
	}
	wanted := make([]int64, len(sets))
	shared := make([][]int, len(sets))
	for i, set := range sets {
		wanted[i] = requiredTargetForMode(s.reqs[i])
		for _, idx := range set {
			card := s.cards[idx].device
			if card.SupportType == SupportTypeMemorySlice {
				free[idx] -= 1 + CapabilityFor(card.Mode).MemorySliceReserve
				if free[idx] < 0 {
					return false
				}
				shared[i] = append(shared[i], idx)
				wanted[i]--
			} else {
				wanted[i] -= card.Memory
			}
		}
	}
	// Move an earlier consumer's quota to another eligible card when that is
	// the only way to satisfy a later consumer (an augmenting path).
	held := make([][]int64, len(sets))
	var claim func(int, int64, []bool) int64
	claim = func(i int, need int64, seen []bool) int64 {
		left := need
		for _, card := range shared[i] {
			if seen[card] {
				continue
			}
			seen[card] = true
			take := min(left, free[card])
			free[card] -= take
			for other, quotas := range held {
				if take == left {
					break
				}
				if other == i || len(quotas) == 0 || quotas[card] == 0 {
					continue
				}
				moved := claim(other, min(left-take, quotas[card]), seen)
				quotas[card] -= moved
				take += moved
			}
			held[i][card] += take
			left -= take
			if left == 0 {
				break
			}
		}
		return need - left
	}
	for i, need := range wanted {
		held[i] = make([]int64, len(free))
		seen := make([]bool, len(free))
		for need > 0 {
			clear(seen)
			got := claim(i, need, seen)
			if got == 0 {
				return false
			}
			need -= got
		}
	}
	return true
}
