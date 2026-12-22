package preinstall

import "fmt"

// orderedApp is what the install-order rule reads from a bundle or a
// declaration entry.
type orderedApp struct {
	name  string
	scope InstallScope
	order int
}

// checkSharedNotAfterPerUser refuses a shared app ordered after a per-user one
// (Market docs/preinstall-principles.md, P6). An install order is a dependency:
// a shared app is installed once for the whole device, and it cannot depend on
// an app each account installs for itself. Market no longer accounts for that
// shape, so the packaging is where it is refused. Apps with the same order do
// not depend on each other and may mix scopes.
func checkSharedNotAfterPerUser(kind string, apps []orderedApp) error {
	var earliest *orderedApp
	for i := range apps {
		if apps[i].scope != InstallScopePerUser {
			continue
		}
		if earliest == nil || apps[i].order < earliest.order {
			earliest = &apps[i]
		}
	}
	if earliest == nil {
		return nil
	}
	for _, app := range apps {
		if app.scope == InstallScopeShared && app.order > earliest.order {
			return fmt.Errorf("%s shared app %q (installOrder %d) is ordered after per-user app %q (installOrder %d); a shared app cannot wait for a per-user one",
				kind, app.name, app.order, earliest.name, earliest.order)
		}
	}
	return nil
}
