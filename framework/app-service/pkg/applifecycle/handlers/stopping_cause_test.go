package handlers_test

import (
	"context"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/handlers"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
)

func TestStopping_AutomaticStopKeepsCause(t *testing.T) {
	for _, tc := range []struct{ reason, cause string }{
		{constants.AppUnschedulable, "pod is pending: 0/1 nodes are available: 1 Insufficient memory."},
		{string(constants.NodePressure), "insufficient memory on eligible nodes for the application's Pods"},
		{string(constants.MetricsUnavailable), "cpu metrics for node worker are unavailable"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			am := newStoppingAM("app1", nil)
			am.Status.Reason = tc.reason
			am.Status.Message = tc.cause

			res := handlers.OnStoppingTick(t.Context(), stoppingWorldFor(am))
			patch, _ := findEffect[domain.PatchAM](res.Effects)
			if patch.Status.Message != tc.cause {
				t.Fatalf("Stopping message = %q, want %q", patch.Status.Message, tc.cause)
			}
			am.Status.Message = patch.Status.Message
			am.Status.Payload = patch.Status.Payload

			res = handlers.OnStoppingWorkloadReady(t.Context(), stoppingWorldFor(am))
			want := "app1 stopped: " + tc.cause
			patch, _ = findEffect[domain.PatchAM](res.Effects)
			if patch.Status.Message != want || patch.Status.Reason != tc.reason {
				t.Fatalf("Stopped status = (%q, %q), want (%q, %q)", patch.Status.Reason, patch.Status.Message, tc.reason, want)
			}
			rec, _ := findEffect[domain.AppendOpRecord](res.Effects)
			if rec.Record.Message != want {
				t.Fatalf("OpRecord message = %q, want %q", rec.Record.Message, want)
			}
		})
	}
}

// A user stop keeps today's messages: progress while stopping,
// "<app> stopped." at the end.
func TestStopping_UserStopKeepsPlainMessages(t *testing.T) {
	for _, reason := range []string{"StopRequested", "StopByUser", "", "SomethingElse"} {
		t.Run(reason, func(t *testing.T) {
			am := newStoppingAM("app1", nil)
			am.Status.Reason = reason
			am.Status.Message = "user requested stop; transitioning to Stopping"

			res := handlers.OnStoppingTick(context.Background(), stoppingWorldFor(am))
			patch, _ := findEffect[domain.PatchAM](res.Effects)
			if patch.Status.Message == am.Status.Message {
				t.Fatalf("Stopping message kept %q on a non-automatic stop", patch.Status.Message)
			}

			am.Status.Payload = map[string]string{handlers.PayloadStoppingPhase: handlers.PhaseStoppingScale}
			res = handlers.OnStoppingWorkloadReady(context.Background(), stoppingWorldFor(am))
			patch, _ = findEffect[domain.PatchAM](res.Effects)
			if patch.Status.Message != "app1 stopped." {
				t.Fatalf("Stopped message = %q, want %q", patch.Status.Message, "app1 stopped.")
			}
		})
	}
}
