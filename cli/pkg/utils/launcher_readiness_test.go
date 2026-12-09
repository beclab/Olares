package utils

import (
	"helm.sh/helm/v3/pkg/release"
	helmtime "helm.sh/helm/v3/pkg/time"
	"testing"
	"time"
)

func TestOnlyEquivalentAbandonedLauncherUpgradeCanRecover(t *testing.T) {
	now := time.Now()
	deployed := &release.Release{Version: 3, Manifest: "existing", Config: map[string]any{"bfl": "existing"}}
	for _, tc := range []struct {
		name, manifest string
		age            time.Duration
		status         release.Status
		want           bool
	}{
		{"stale identical", "existing", 30 * time.Minute, release.StatusPendingUpgrade, true},
		{"active identical", "existing", time.Minute, release.StatusPendingUpgrade, false},
		{"changed manifest", "candidate", 30 * time.Minute, release.StatusPendingUpgrade, false},
		{"abandoned install", "existing", 30 * time.Minute, release.StatusPendingInstall, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			latest := &release.Release{Version: 4, Manifest: tc.manifest, Config: deployed.Config,
				Info: &release.Info{Status: tc.status, LastDeployed: helmtime.Time{Time: now.Add(-tc.age)}}}
			if got := recoverableLauncherUpgrade(latest, deployed, now); got != tc.want {
				t.Fatalf("recoverable=%v, want %v", got, tc.want)
			}
		})
	}
}
