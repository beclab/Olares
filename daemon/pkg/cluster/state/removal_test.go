package state

import "testing"

func TestForgetFailedRemoval(t *testing.T) {
	TerminusStateMu.Lock()
	defer TerminusStateMu.Unlock()
	before := CurrentState
	defer func() { CurrentState = before }()
	for from, want := range map[ProcessingState]ProcessingState{Failed: "", InProgress: InProgress, Completed: Completed} {
		CurrentState.UninstallingState = from
		if forgetFailedRemoval(); CurrentState.UninstallingState != want {
			t.Errorf("%q became %q", from, CurrentState.UninstallingState)
		}
	}
}
