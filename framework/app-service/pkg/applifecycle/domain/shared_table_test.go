package domain

import (
	"testing"

	"github.com/beclab/api/pkg/applifecycle"
)

// The state rules live in github.com/beclab/api/pkg/applifecycle, shared with
// Market and olares-cli. The state machine is built on them, and this test
// keeps the two from drifting: a rule changed there without the matching
// edges here (or the other way round) fails in this repository's CI, before
// any consumer sees it.
func TestDefaultTableMatchesSharedLifecycle(t *testing.T) {
	for _, s := range AllStates {
		for _, op := range AllOps {
			if got, want := DefaultTable.AllowsOp(s, op), applifecycle.Allows(s, op); got != want {
				t.Errorf("AllowsOp(%q, %s) = %t, shared table says %t", s, op, got, want)
			}
		}
		if s == InitialState {
			continue
		}
		c := applifecycle.ClassOf(s)
		for _, check := range []struct {
			name      string
			got, want bool
		}{
			{"operating", DefaultTable.IsOperating(s), c.Has(applifecycle.Operating)},
			{"canceling", DefaultTable.IsCanceling(s), c.Has(applifecycle.Canceling)},
			{"cancelable", DefaultTable.IsCancelable(s), c.Has(applifecycle.Cancelable)},
			{"reinstallable", DefaultTable.IsReinstallable(s), c.Has(applifecycle.Reinstallable)},
		} {
			if check.got != check.want {
				t.Errorf("%q %s = %t, shared table says %t", s, check.name, check.got, check.want)
			}
		}
	}
}

// Every state the shared table declares is reachable in the state machine. A
// state added there without edges here would be accepted by consumers and
// never entered by app-service.
func TestEverySharedStateIsReachable(t *testing.T) {
	for _, to := range applifecycle.States() {
		reachable := false
		for _, from := range AllStates {
			if DefaultTable.Allows(from, to) {
				reachable = true
				break
			}
		}
		if !reachable {
			t.Errorf("state %q is in the shared table but no edge enters it", to)
		}
	}
}

// An accepted operation lands where the shared table says, and that landing is
// an edge of the state machine.
func TestLandingsAreEdges(t *testing.T) {
	for _, s := range AllStates {
		for _, op := range AllOps {
			landing, ok := applifecycle.Landing(s, op)
			if !ok {
				continue
			}
			if !DefaultTable.Allows(s, landing) {
				t.Errorf("%q %s lands in %q, which is not an edge", s, op, landing)
			}
		}
	}
}
