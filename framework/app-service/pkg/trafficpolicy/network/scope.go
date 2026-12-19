package network

import (
	"encoding/json"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// A watch is cluster-wide. Only reserved namespaces and namespaces carrying
// protected Olares business labels are candidates for policy changes.
func active(ns *core.Namespace) bool {
	return ns != nil && ns.UID != "" && ns.Name != "" && ns.Name != ControlNamespace &&
		!security.IsPublicNamespace(ns.Name) && ns.DeletionTimestamp == nil && ns.Status.Phase == core.NamespaceActive
}

func managed(ns *core.Namespace) bool {
	if !active(ns) {
		return false
	}
	user, _ := security.IsUserInternalNamespaces(ns.Name)
	l := ns.Labels
	return isInfrastructure(ns.Name) || user || l[security.NamespaceOwnerLabel] != "" ||
		l[security.NamespaceSharedLabel] == "true" || l[security.NamespaceMiddlewareLabel] == "true" ||
		l[constants.AppSharedLabel] == constants.AppSharedTrue || l[constants.ApplicationNameLabel] != ""
}

// Older V1 installers can create a name-only namespace before patching
// workload labels. A unique manager may request isolation, never a grant.
func (x Index) awaitingLabels(ns *core.Namespace) bool {
	ids := x.identities[ns.Name]
	return ns.Labels["name"] == ns.Name && len(ids) == 1 && !ids[0].shared &&
		!ids[0].subchart && ns.Name == ids[0].name+"-"+ids[0].owner
}

type appIdentity struct {
	name, owner      string
	shared, subchart bool
}

// Build this index once per complete snapshot. Never authorize a tenant
// solely from a namespace name, an owner label, or a stale policy.
func (x Index) indexManager(m *app.ApplicationManager) {
	s := &m.Spec
	if s.AppOwner == "" || s.AppName == "" {
		return
	}
	add := func(ns string, shared, subchart bool) {
		if ns != "" {
			x.identities[ns] = append(x.identities[ns], appIdentity{s.AppName, s.AppOwner, shared, subchart})
		}
	}
	if appcfg.IsShared(m) {
		add(apputils.SharedAppNamespace(s.AppName), true, false)
	} else {
		add(s.AppNamespace, false, false)
	}
	var cfg appcfg.ApplicationConfig
	if s.Config != "" && json.Unmarshal([]byte(s.Config), &cfg) == nil {
		for i := range cfg.SubCharts {
			chart := &cfg.SubCharts[i]
			add(appcfg.ChartNamespace(chart, s.AppOwner), chart.Shared, true)
		}
	}
}

func (x Index) verified(ns *core.Namespace) bool {
	l := ns.Labels
	owner := l[security.NamespaceOwnerLabel]
	if owner != "" && len(validation.IsDNS1123Label(owner)) != 0 {
		return false
	}
	if user, want := security.IsUserInternalNamespaces(ns.Name); user {
		return owner != "" && owner == want
	}
	name := l[constants.ApplicationNameLabel]
	installer := l[constants.ApplicationInstallUserLabel]
	v3 := l[constants.AppSharedLabel] == constants.AppSharedTrue
	shared := l[security.NamespaceSharedLabel] == "true"
	for _, id := range x.identities[ns.Name] {
		if name != "" && id.name != name || installer != "" && id.owner != installer {
			continue
		}
		switch {
		case v3:
			if id.shared && !id.subchart && id.owner == owner {
				return true
			}
		case shared:
			if id.shared && id.subchart && name == id.name && (owner == id.owner || owner == "" && installer == id.owner) {
				return true
			}
		case !id.shared && id.owner == owner:
			return true
		}
	}
	return false
}

func (x Index) gatewayCallers(spaces []core.Namespace) map[string][]string {
	callers := map[string][]string{}
	for i := range spaces {
		ns := &spaces[i]
		if !managed(ns) || isInfrastructure(ns.Name) || !x.verified(ns) {
			continue
		}
		if owner := ns.Labels[security.NamespaceOwnerLabel]; owner != "" {
			callers[owner] = append(callers[owner], ns.Name)
		}
	}
	for _, names := range callers {
		slices.Sort(names)
	}
	return callers
}

// Helm stores each revision as a dynamically named Secret. Only grant access
// inside the registered chart namespace, including before its first Pod exists.
func (x Index) HelmNamespace(ns *core.Namespace) bool {
	if !active(ns) || isInfrastructure(ns.Name) {
		return false
	}
	if user, _ := security.IsUserInternalNamespaces(ns.Name); user {
		return false
	}
	l := ns.Labels
	app, installer := l[constants.ApplicationNameLabel], l[constants.ApplicationInstallUserLabel]
	owner := l[security.NamespaceOwnerLabel]
	if app == "" || installer == "" || (owner != "" && owner != installer) {
		return false
	}
	for _, id := range x.identities[ns.Name] {
		if id.name == app && id.owner == installer {
			return true
		}
	}
	return false
}
