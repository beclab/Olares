package upgrade

import (
	"testing"

	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/task"
)

func TestLinkerdUpgradeOrder(t *testing.T) {
	tasks := getUpgraderByVersion(version_1_12_9).UpgradeSystemComponents()
	var traffic, mesh, system int
	for i, entry := range tasks {
		switch entry.GetName() {
		case "UpgradeTrafficPolicy":
			traffic = i + 1
		case "UpgradeLinkerd":
			mesh = i + 1
			local := entry.(*task.LocalTask)
			if _, ok := local.Action.(*upgradeLinkerd); !ok || local.Retry < 1 {
				t.Fatal("upgrade must never bootstrap a CA")
			}
		case "UpgradeSystemComponents":
			system = i + 1
		}
	}
	if traffic == 0 || traffic+1 != mesh || mesh >= system {
		t.Fatalf("traffic=%d linkerd=%d system=%d", traffic, mesh, system)
	}
}

func TestBlockFrameworkWithoutLinkerd(t *testing.T) {
	pipeline := cache.NewCache()
	u := new(upgradeLinkerd)
	u.PipelineCache = pipeline
	if u.Execute(nil) == nil {
		t.Fatal("missing traffic rollout accepted")
	}
	if upgradeFramework(t.Context(), pipeline, "") == nil {
		t.Fatal("missing linkerd release accepted")
	}
}
