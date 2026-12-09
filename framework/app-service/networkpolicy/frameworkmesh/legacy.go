package frameworkmesh

import (
	"encoding/json"
	"fmt"
	"slices"
)

// ImportFramework converts legacy release enrollment into a single forward-only
// workload phase and per-tenant capabilities. It is never read from chart values
// when reconciling a deployed controller inventory.
func ImportFramework(api, market any) (Framework, error) {
	var a struct {
		Strict                                                                    bool
		Tenants, UserProvisioners, SystemEnvWriterTenants, MarketLifecycleTenants []string
	}
	var m struct {
		Prepare, Activate bool
		Tenants           []string
	}
	for _, section := range []struct{ source, target any }{{api, &a}, {market, &m}} {
		raw, err := json.Marshal(section.source)
		if err != nil {
			return Framework{}, err
		}
		if err := json.Unmarshal(raw, section.target); err != nil {
			return Framework{}, err
		}
	}
	f := Framework{Phase: Prepared}
	if a.Strict {
		f.Phase = StrictAPI
	}
	if m.Prepare {
		if a.Strict {
			f.Phase = PreparedMarket
		} else {
			f.Phase = LegacyPreparedMarket
		}
	}
	if m.Activate {
		if !m.Prepare || !a.Strict {
			return f, fmt.Errorf("Market requires preparation")
		}
		f.Phase = StrictMarket
	}
	for _, list := range [][]string{a.UserProvisioners, a.SystemEnvWriterTenants, a.MarketLifecycleTenants, m.Tenants} {
		seen := map[string]bool{}
		for _, t := range list {
			if !slices.Contains(a.Tenants, t) || seen[t] {
				return f, fmt.Errorf("duplicate or unenrolled tenant %q", t)
			}
			seen[t] = true
		}
	}
	for _, name := range a.Tenants {
		f.Tenants = append(f.Tenants, Tenant{Name: name, Provisioner: slices.Contains(a.UserProvisioners, name), EnvironmentWriter: slices.Contains(a.SystemEnvWriterTenants, name), MarketReader: slices.Contains(m.Tenants, name), MarketWriter: slices.Contains(a.MarketLifecycleTenants, name)})
	}
	return f, f.Validate()
}
