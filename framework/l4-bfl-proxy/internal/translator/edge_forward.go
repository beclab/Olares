package translator

import (
	"slices"
	"strings"

	"github.com/beclab/l4-bfl-proxy/internal/ir"
	"github.com/beclab/l4-bfl-proxy/internal/message"
	"k8s.io/apimachinery/pkg/util/validation"
)

const edgeForwardClusterName = "app_gateway_edge_forward"

// buildEdgeForwardVirtualHosts builds Host-preserving reverse-proxy vhosts to AGW.
// L4 authorizes browser traffic, and AGW owns all upstream routing.
func (t *Translator) buildEdgeForwardVirtualHosts(user *message.UserInfo, zone string, clusterSet map[string]*ir.ClusterIR, extraNoAuthHosts ...string) []*ir.VirtualHostIR {
	if user == nil || t == nil {
		return nil
	}
	agw := t.clusterForAppGateway(edgeForwardClusterName)
	if agw == nil {
		return nil
	}
	clusterSet[edgeForwardClusterName] = agw

	domains := edgeForwardDomains(user, zone)
	if len(domains) == 0 {
		return nil
	}
	// Login and activation must reach their own handlers without an ExtAuth
	// check. Shared routes keep the AGW caller-JWT contract.
	withoutExtAuth := map[string]bool{}
	if zone != "" {
		withoutExtAuth["auth."+zone] = true
		withoutExtAuth["wizard."+zone] = true
		withoutExtAuth[toLocalDomain("auth."+zone)] = true
		withoutExtAuth[toLocalDomain("wizard."+zone)] = true
	}
	// Application-defined aliases must never create an authentication exception.
	for _, host := range extraNoAuthHosts {
		withoutExtAuth[host] = true
	}
	makeVHost := func(suffix string, domains []string, check bool) *ir.VirtualHostIR {
		var extAuth *ir.ExtAuthConfigIR
		var authHeaders map[string]string
		if check {
			// The gateway rewrites this check onto the entrance receiver.
			extAuth = buildAppExtAuthConfig(user)
			// The router overwrites client copies after ExtAuth succeeds.
			// The Desktop authorizer receives these through Entry mTLS and
			// checks the original resource even with a fixed verification path.
			authHeaders = map[string]string{
				"X-Original-URL":    "%REQ(x-forwarded-proto?:SCHEME)%://%REQ(:AUTHORITY)%%REQ(:PATH)%",
				"X-Original-Method": "%REQ(:METHOD)%",
			}
		}
		return &ir.VirtualHostIR{
			Name:     "edge_forward_" + user.Name + suffix,
			Domains:  domains,
			Language: user.Language,
			UserZone: zone,
			UserName: user.Name,
			Routes: []*ir.HTTPRouteIR{{
				Name:             "edge_forward_root_" + user.Name + suffix,
				PathPrefix:       "/",
				Cluster:          edgeForwardClusterName,
				WebSocketUpgrade: true,
				ExtAuth:          extAuth,
				RequestHeaders:   authHeaders,
			}},
		}
	}
	allowed := make(map[string]bool, len(user.AllowedDomains))
	for _, host := range user.AllowedDomains {
		host = strings.ToLower(strings.TrimSpace(host))
		if host != "" && !strings.ContainsAny(host, "*:/") {
			allowed[host] = true
		}
	}
	selected := make(map[string]bool, len(domains))
	for domain := range domains {
		selected[domain] = true
		if suffix, wildcard := strings.CutPrefix(domain, "*."); wildcard {
			for host := range withoutExtAuth {
				if label, ok := strings.CutSuffix(host, "."+suffix); ok && label != "" && !strings.Contains(label, ".") {
					selected[host] = true
				}
			}
			for host := range allowed {
				if label, ok := strings.CutSuffix(host, "."+suffix); ok && label != "" && !strings.Contains(label, ".") {
					selected[host] = true
				}
			}
		}
	}
	var out []*ir.VirtualHostIR
	for _, group := range []struct {
		suffix        string
		check, public bool
	}{
		{"", true, false}, {"_public", true, true},
		{"_no_auth", false, false}, {"_no_auth_public", false, true},
	} {
		var hosts []string
		for host := range selected {
			if domains[host] != (edgeResponse{}) && !withoutExtAuth[host] {
				continue
			}
			if group.check == !withoutExtAuth[host] && group.public == (user.DenyAll && allowed[host]) {
				hosts = append(hosts, host)
			}
		}
		if len(hosts) > 0 {
			slices.Sort(hosts)
			out = append(out, makeVHost(group.suffix, hosts, group.check))
		}
	}
	// Never apply one entrance's cookies, response headers or Lua to a
	// wildcard or to a different origin sharing a certificate.
	var exact []string
	for host, response := range domains {
		if response != (edgeResponse{}) && !withoutExtAuth[host] {
			exact = append(exact, host)
		}
	}
	slices.Sort(exact)
	for _, host := range exact {
		response := domains[host]
		vh := makeVHost("_host_"+host, []string{host}, true)
		vh.EnableOIDC, vh.EnableWindowPushState = response.oidc, response.pushState
		vh.IsFileserver, vh.IsCustomDomain = response.files, response.custom
		out = append(out, vh)
	}

	// Exact retired hosts take precedence over *.zone. Never replace a live
	// Wizard or an explicit domain claim. All other paths retain ExtAuth.
	var handoffs []string
	for _, guest := range user.WizardHandoffs {
		label := "wizard-" + guest
		if len(validation.IsDNS1123Label(label)) != 0 {
			continue
		}
		host := label + "." + zone
		for _, domain := range []string{host, toLocalDomain(host)} {
			if !selected[domain] && len(validation.IsDNS1123Subdomain(domain)) == 0 {
				handoffs = append(handoffs, domain)
				selected[domain] = true
			}
		}
	}
	if len(handoffs) > 0 {
		vh := makeVHost("_wizard_handoff", handoffs, true)
		status := func(path string) *ir.HTTPRouteIR {
			return &ir.HTTPRouteIR{
				Name:           "wizard_handoff_" + user.Name + "_" + path,
				PathExact:      "/bfl/info/v1/" + path,
				HeaderMatches:  []ir.HeaderMatchIR{{Name: ":method", Exact: "GET"}},
				DirectResponse: misdirectedResponse(),
			}
		}
		vh.Routes = append([]*ir.HTTPRouteIR{status("olares-info"), status("terminus-info")}, vh.Routes...)
		out = append(out, vh)
	}
	return out
}

type edgeResponse struct {
	oidc, pushState, files, custom bool
}

func edgeForwardDomains(user *message.UserInfo, zone string) map[string]edgeResponse {
	out := make(map[string]edgeResponse)
	local, _, _ := strings.Cut(zone, ".")
	local += ".olares.local"
	if zone != "" {
		out[zone], out["*."+zone] = edgeResponse{}, edgeResponse{}
		if strings.Contains(zone, ".") {
			out[local], out["*."+local] = edgeResponse{}, edgeResponse{}
		}
	}
	custom := func(host string) {
		if host == "" {
			return
		}
		host = strings.ToLower(host)
		if len(validation.IsDNS1123Subdomain(host)) != 0 {
			return
		}
		// A configured alias must not change platform hosts' response policy.
		if host == zone || host == local || strings.HasSuffix(host, "."+zone) || strings.HasSuffix(host, "."+local) {
			if _, exists := out[host]; !exists {
				out[host] = edgeResponse{}
			}
			return
		}
		out[host] = edgeResponse{custom: true}
	}
	for _, app := range user.Apps {
		if app == nil {
			continue
		}
		_, oidc := app.Settings["oidc.client.id"]
		if !oidc && !app.IsSysApp && app.Settings[settingsCustomDomain] == "" &&
			!slices.ContainsFunc(app.Entrances, func(e *message.EntranceInfo) bool { return e != nil && e.WindowPushState }) {
			continue
		}
		for _, origin := range appEntranceHosts(user, app, zone, false) {
			custom(origin.thirdParty)
			if origin.entrance.Host == "" || zone == "" {
				continue
			}
			response := edgeResponse{oidc: oidc, pushState: origin.entrance.WindowPushState}
			if response == (edgeResponse{}) && !filesCORSApps[origin.prefix] {
				continue
			}
			for _, host := range origin.domains {
				label, suffix, _ := strings.Cut(host, ".")
				if len(validation.IsDNS1123Label(label)) != 0 || (suffix != zone && suffix != local) ||
					label == "auth" || label == "desktop" || label == "wizard" || strings.HasPrefix(label, "wizard-") {
					continue
				}
				if filesCORSApps[label] {
					if app.IsSysApp && app.Appid == "olares-app" && origin.entrance.Name == label && origin.prefix == label {
						out[host] = edgeResponse{files: true, oidc: oidc, pushState: origin.entrance.WindowPushState}
					}
					continue
				}
				if response != (edgeResponse{}) {
					out[host] = response
				}
			}
		}
	}
	for _, cert := range user.CustomDomainCerts {
		if cert != nil {
			custom(cert.Domain)
		}
	}
	return out
}
