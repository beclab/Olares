package market

import "testing"

// The --watch terminal sets come from beclab/api's applifecycle table, the one
// app-service is built on. The hand-written copy they replace had drifted:
// these three cancel-failed states were missing, so a failed cancel in one of
// them was only noticed at --watch-timeout, and four canceled states that
// app-service never reports were listed.
func TestWatchStateSetsFollowTheLifecycleTable(t *testing.T) {
	for _, s := range []string{"initializingCancelFailed", "upgradePendingCancelFailed", "upgradeDownloadingCancelFailed",
		"pendingCancelFailed", "installingCancelFailed", "resumingCancelFailed"} {
		if !cancelFailedStates[s] {
			t.Errorf("cancelFailedStates is missing %q", s)
		}
	}
	for _, s := range []string{"initializingCanceled", "upgradingCanceled", "applyingEnvCanceled", "resumingCanceled"} {
		if canceledStates[s] {
			t.Errorf("canceledStates lists %q, which app-service never reports", s)
		}
	}
	for _, s := range []string{"pendingCanceled", "downloadingCanceled", "installingCanceled"} {
		if !canceledStates[s] {
			t.Errorf("canceledStates is missing %q", s)
		}
	}
	for _, s := range []string{"downloadFailed", "installFailed", "uninstallFailed", "upgradeFailed", "stopFailed", "resumeFailed", "applyEnvFailed", "failed"} {
		if !operationFailedStates[s] {
			t.Errorf("operationFailedStates is missing %q", s)
		}
	}
	if cancelFailedStates["installCancelFailed"] != true {
		t.Error("retired cancel-failed spellings older app-service releases report must stay terminal")
	}
}
