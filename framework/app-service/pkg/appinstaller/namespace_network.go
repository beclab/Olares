package appinstaller

import (
	"fmt"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	core "k8s.io/api/core/v1"
)

// Only resume an unlabelled legacy namespace at a deterministic install path.
func (h *HelmOps) installNamespace(name string, sharedChart bool) bool {
	if !sharedChart && name == apputils.ResolveInstallNamespace(h.app.AppName, h.app.OwnerName, h.app) {
		return true
	}
	for i := range h.app.SubCharts {
		chart := &h.app.SubCharts[i]
		if chart.Shared == sharedChart && name == appcfg.ChartNamespace(chart, h.app.OwnerName) {
			return true
		}
	}
	return false
}

// Stamp application identity at creation, including the early OIDC and
// credential paths. SecurityReconciler still owns workload-derived labels.
// Only an installed chart owned by this manager may be torn down. A shared
// subchart may still be owned by its original installer.
func (h *HelmOps) checkRemoval(ns *core.Namespace) error {
	shared := h.installNamespace(ns.Name, true)
	if (!shared && !h.installNamespace(ns.Name, false)) || !apputils.MatchesAppNamespace(ns, h.app.AppName, h.app.OwnerName, shared) {
		return fmt.Errorf("application namespace identity conflict in %s", ns.Name)
	}
	return nil
}
