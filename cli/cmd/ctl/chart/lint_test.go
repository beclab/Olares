package chart

import (
	"github.com/beclab/oac"
	"testing"
)

func TestLintPolicyStage(t *testing.T) {
	for _, tc := range []struct {
		name, stage string
		want        oac.Stage
	}{
		{"default", "", oac.StageListing},
		{"listing", "listing", oac.StageListing},
		{"installation", "installation", oac.StageInstallation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checker := oac.New(buildOACOptions(&lintOpts{Stage: tc.stage})...)
			if got := checker.Stage(); got != tc.want {
				t.Fatalf("stage=%q, want %q", got, tc.want)
			}
		})
	}
	cmd := NewCmdChartLint()
	if got := cmd.Flags().Lookup("stage").DefValue; got != "listing" {
		t.Fatalf("flag default=%q", got)
	}
}

func TestLintRejectsInvalidStageBeforeReadingChart(t *testing.T) {
	err := runLint("does-not-exist", &lintOpts{Stage: "unknown"})
	if err == nil || err.Error() != `invalid stage "unknown": expected listing or installation` {
		t.Fatalf("unexpected error: %v", err)
	}
}
