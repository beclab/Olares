package appinstaller

import (
	"fmt"
	"maps"
	"os"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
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
func (h *HelmOps) appNamespace(name string, sharedChart bool) (*core.Namespace, error) {
	api := h.client.KubeClient.Kubernetes().CoreV1().Namespaces()
	ns, err := api.Get(h.ctx, name, meta.GetOptions{})
	create := apierrors.IsNotFound(err)
	if create {
		ns = &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name, Labels: map[string]string{"name": name}}}
	} else if err != nil {
		return nil, err
	}
	before := maps.Clone(ns.Labels)
	annotations := maps.Clone(ns.Annotations)
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	owner := ns.Labels[security.NamespaceOwnerLabel]
	installer := ns.Labels[constants.ApplicationInstallUserLabel]
	app := ns.Labels[constants.ApplicationNameLabel]
	// Preserve a previously installed shared chart's owner.
	unidentified := !create && owner == "" && app == "" && installer == ""
	if h.app.OwnerName == "" || h.app.AppName == "" || unidentified && (ns.Labels["name"] != name || !h.installNamespace(name, sharedChart)) ||
		ns.DeletionTimestamp != nil || app != "" && app != h.app.AppName ||
		!sharedChart && (owner != "" && owner != h.app.OwnerName || installer != "" && installer != h.app.OwnerName) {
		return nil, fmt.Errorf("application namespace identity conflict in %s", name)
	}
	ns.Labels[constants.ApplicationNameLabel] = h.app.AppName
	if installer == "" {
		ns.Labels[constants.ApplicationInstallUserLabel] = h.app.OwnerName
	}
	if sharedChart {
		ns.Labels[security.NamespaceSharedLabel] = "true"
	}
	if h.app.IsShared() {
		ns.Labels[constants.AppSharedLabel] = constants.AppSharedTrue
	}
	if _, managed := os.LookupEnv("TRAFFIC_ENTRY_UID"); managed && (sharedChart || h.app.IsShared()) {
		mesh.SecureSharedNamespace(ns)
	}
	if create {
		ns, err = api.Create(h.ctx, ns, meta.CreateOptions{})
	} else if !maps.Equal(before, ns.Labels) || !maps.Equal(annotations, ns.Annotations) {
		ns, err = api.Update(h.ctx, ns, meta.UpdateOptions{})
	}
	if err != nil {
		return nil, err
	}
	if err = helm.WaitForReleaseAccess(h.ctx, h.client.KubeClient.Kubernetes(), name); err != nil {
		return nil, err
	}
	return ns, nil
}

// Only an installed chart owned by this manager may be torn down. A shared
// subchart may still be owned by its original installer.
func (h *HelmOps) checkRemoval(ns *core.Namespace) error {
	shared := h.installNamespace(ns.Name, true)
	if (!shared && !h.installNamespace(ns.Name, false)) || !apputils.MatchesAppNamespace(ns, h.app.AppName, h.app.OwnerName, shared) {
		return fmt.Errorf("application namespace identity conflict in %s", ns.Name)
	}
	return nil
}

// PrepareApplicationNetwork runs before Helm can submit the first workload.
func (h *HelmOps) PrepareApplicationNetwork(name string, sharedChart bool) error {
	ns, err := h.appNamespace(name, sharedChart)
	if err != nil {
		return err
	}
	return network.WaitForApplication(h.ctx, h.client.KubeClient.Kubernetes(), ns)
}
