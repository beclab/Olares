package translator

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	accesslogv3 "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	mutationrulesv3 "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	rbac_configv3 "github.com/envoyproxy/go-control-plane/envoy/config/rbac/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	accesslogfilev3 "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/file/v3"
	extauthzv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_authz/v3"
	headermutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/header_mutation/v3"
	luav3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/lua/v3"
	rbac_filterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/rbac/v3"
	routerv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/router/v3"
	proxyprotocolv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/proxy_protocol/v3"
	tlsinspectorv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/tls_inspector/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	tcpproxyv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/tcp_proxy/v3"
	udpproxyv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/udp/udp_proxy/v3"
	earlyheadermutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/early_header_mutation/header_mutation/v3"
	ppupstreamv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/proxy_protocol/v3"
	rawtransportv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/raw_buffer/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	"github.com/envoyproxy/go-control-plane/pkg/wellknown"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/beclab/l4-bfl-proxy/internal/ir"
	"github.com/beclab/l4-bfl-proxy/internal/message"
	"github.com/telepresenceio/watchable"
	"k8s.io/klog/v2"
)

const (
	robotsTagHeader = "X-Robots-Tag"
	robotsTagValue  = "noindex, nofollow, noarchive, nosnippet"
)

func robotsTagHeaderOption() *corev3.HeaderValueOption {
	return &corev3.HeaderValueOption{
		Header:       &corev3.HeaderValue{Key: robotsTagHeader, Value: robotsTagValue},
		AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
	}
}

const subFilterLuaScript = `
local PUSH_STATE_SCRIPT = "<script>\n" ..
  "(function () {\n" ..
  "  if (window.top == window) {\n" ..
  "    return;\n" ..
  "  }\n" ..
  "  const originalPushState = history.pushState;\n" ..
  "  const pushStateEvent = new Event(\"pushstate\");\n" ..
  "  history.pushState = function (...args) {\n" ..
  "    originalPushState.apply(this, args);\n" ..
  "    window.dispatchEvent(pushStateEvent);\n" ..
  "  };\n" ..
  "  window.addEventListener(\"pushstate\", () => {\n" ..
  "    window.parent.postMessage(\n" ..
  "      {type: \"locationHref\", message: location.href},\n" ..
  "      \"*\"\n" ..
  "    );\n" ..
  "  });\n" ..
  "})();\n" ..
  "</script>"

-- F2: clear Set-Cookie Domain= values (parity with historic oes set_cookie_tpl).
local COOKIE_DOMAIN_PATTERN = "Domain=([^;]*)"

function rewrite_set_cookie_domains(response_handle)
  local headers = response_handle:headers()
  local n = headers:getNumValues("Set-Cookie")
  if n == 0 then return end
  local cookies = {}
  for i = 0, n - 1 do
    local v = headers:getAtIndex("Set-Cookie", i)
    if v and v ~= "" then
      table.insert(cookies, v)
    end
  end
  local first = true
  for _, cookie in ipairs(cookies) do
    local updated = cookie
    local set_cookie_domain = string.match(cookie, COOKIE_DOMAIN_PATTERN)
    if set_cookie_domain ~= nil and set_cookie_domain ~= "" then
      updated = string.gsub(cookie, COOKIE_DOMAIN_PATTERN, "Domain=", 1)
    end
    if first then
      headers:replace("Set-Cookie", updated)
      first = false
    else
      headers:add("Set-Cookie", updated)
    end
  end
end

function envoy_on_request(request_handle)
  local meta = request_handle:metadata()
  if not meta then return end
  local pushstate = meta:get("pushstate")
  local language = meta:get("language")
  if not pushstate and not language then return end
  local dm = request_handle:streamInfo():dynamicMetadata()
  dm:set("envoy.filters.http.lua", "needs_sub_filter", "1")
  if pushstate then
    dm:set("envoy.filters.http.lua", "pushstate", pushstate)
  end
  if language then
    dm:set("envoy.filters.http.lua", "language", language)
  end
end

function envoy_on_response(response_handle)
  -- Always rewrite Cookie Domain before optional HTML body filters.
  rewrite_set_cookie_domains(response_handle)

  local dm = response_handle:streamInfo():dynamicMetadata():get("envoy.filters.http.lua")
  if not dm or not dm["needs_sub_filter"] then return end

  local ct = response_handle:headers():get("content-type")
  if not ct or not string.find(ct, "text/html") then return end

  local body = response_handle:body()
  if not body or body:length() == 0 then return end
  local body_str = body:getBytes(0, body:length())

  local modified = false
  local pushstate = dm["pushstate"]
  if pushstate then
    local new_str = string.gsub(body_str, "</html>", PUSH_STATE_SCRIPT .. "\n</html>", 1)
    if new_str ~= body_str then
      body_str = new_str
      modified = true
    end
  end

  local language = dm["language"]
  if language then
    local meta_tag = '<meta name="terminus-language" content="' .. language .. '"/>'
    local new_str = string.gsub(body_str, "</head>", meta_tag .. "\n</head>", 1)
    if new_str ~= body_str then
      body_str = new_str
      modified = true
    end
  end

  if modified then
    body:setBytes(body_str)
    response_handle:headers():replace("content-length", tostring(#body_str))
  end
end
`

const registryRealmLuaScript = `
-- zot emits a relative realm, and Docker requires an absolute token URL.
-- Replace only that parameter, preserving service, scope and error.
local function rewrite_registry_realm(headers, realm)
  local name = "www-authenticate"
  local relative_realm = 'realm="/token"'
  local count = headers:getNumValues(name)
  local values = {}
  local changed = false
  for i = 0, count - 1 do
    local value = headers:getAtIndex(name, i)
    if value:sub(1, 7) == "Bearer " then
      local first, last = value:find(relative_realm, 1, true)
      if first then
        value = value:sub(1, first - 1) .. 'realm="' .. realm .. '"' .. value:sub(last + 1)
        changed = true
      end
    end
    values[#values + 1] = value
  end
  if changed then
    headers:remove(name)
    for _, value in ipairs(values) do
      headers:add(name, value)
    end
  end
end

function envoy_on_response(response_handle)
  rewrite_registry_realm(response_handle:headers(), registry_realm)
end
`

// xForwardedProtoValue mirrors nginx:
//
//	map $http_x_forwarded_proto $x_forwarded_proto {
//	    ""      $scheme;
//	    default $http_x_forwarded_proto;
//	}
const xForwardedProtoValue = "%REQ(x-forwarded-proto?:SCHEME)%"

// xOriginalURLValue is the original client URL for Authelia /api/verify/.
// Envoy path_prefix rewrites the auth check path to /api/verify/<orig>, so
// without this header Authelia builds rd from the check URI (e.g. /api/verify//).
const xOriginalURLValue = "%REQ(x-forwarded-proto?:SCHEME)%://%REQ(:AUTHORITY)%%REQ(:PATH)%"

// autheliaVerifyPathPrefix is the filter-default Authelia Legacy verify path.
// Per-route overrides are only emitted when PathPrefix differs from this value.
const autheliaVerifyPathPrefix = "/api/verify/"

var (
	tcpIdleTimeout        = time.Hour
	httpStreamIdleTimeout = 30 * time.Minute
	connectTimeout        = 5 * time.Second
	routeTimeout          = 5 * time.Minute
	// clusterIdleTimeout is the idle timeout applied to upstream HTTP connections
	// via CommonHttpProtocolOptions. When a pooled connection is idle for longer
	// than this duration Envoy closes it. Should be set shorter than the backend's
	// own keep-alive limit to avoid "connection reset" errors on reuse.
	clusterIdleTimeout = 10 * time.Second
)

func SetTimeouts(tcpIdle, httpStream, connect, route, clusterIdle time.Duration) {
	tcpIdleTimeout = tcpIdle
	httpStreamIdleTimeout = httpStream
	connectTimeout = connect
	routeTimeout = route
	clusterIdleTimeout = clusterIdle
}

// clientSpoofableIdentityHeaders are stripped at HCM early mutation (before
// any HTTP filter, including ExtAuth) so forged client values never enter the
// filter chain or reach Authelia/upstream. Envoy matches case-insensitively.
func clientSpoofableIdentityHeaders() []string {
	return []string{
		"x-bfl-user",
		"x-caller-appid",
		"x-caller-user",
		"x-olares-caller-jwt",
		"x-olares-user-assertion",
		"x-olares-client-auth",
	}
}

// spoofableAppIdentityHeadersToRemove is the RDS RequestHeadersToRemove list.
// x-bfl-user is intentionally absent: Authelia may set it via
// AllowedUpstreamHeaders after ExtAuth allow; an RDS remove would strip that
// session identity. x-caller-appid stays here as a second strip (never
// reinjected on this path).
func spoofableAppIdentityHeadersToRemove() []string {
	return []string{
		"x-caller-appid",
	}
}

const earlyHeaderMutationExtensionName = "envoy.http.early_header_mutation.header_mutation"

// clientHeaderSanitizationMutations gives early mutation and the first
// HTTP filter the same policy for reserved identity headers.
func clientHeaderSanitizationMutations(entry bool) []*mutationrulesv3.HeaderMutation {
	headers := clientSpoofableIdentityHeaders()
	if entry {
		headers = append(headers, "x-olares-auth-tenant", "x-olares-tenant", "forwarded", "x-forwarded-for", "x-real-ip", "x-original-forwarded-for", "x-envoy-external-address", "x-forwarded-host", "x-forwarded-proto", "x-forwarded-port", "x-forwarded-uri", "x-forwarded-method", "x-original-url", "x-original-method")
	}
	mutations := make([]*mutationrulesv3.HeaderMutation, 0, len(headers)+2)
	for _, header := range headers {
		mutations = append(mutations, &mutationrulesv3.HeaderMutation{Action: &mutationrulesv3.HeaderMutation_Remove{Remove: header}})
	}
	for _, prefix := range []string{"remote-", "authelia-"} {
		mutations = append(mutations, &mutationrulesv3.HeaderMutation{
			Action: &mutationrulesv3.HeaderMutation_RemoveOnMatch_{
				RemoveOnMatch: &mutationrulesv3.HeaderMutation_RemoveOnMatch{
					KeyMatcher: &matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Prefix{Prefix: prefix}, IgnoreCase: true},
				},
			},
		})
	}
	return mutations
}

// buildEarlyClientIdentityStripExtensions prepares inbound identity headers
// before the HTTP filter chain. Auth and business hops set forwarding context.
func buildEarlyClientIdentityStripExtensions(entry bool) []*corev3.TypedExtensionConfig {
	return []*corev3.TypedExtensionConfig{{
		Name:        earlyHeaderMutationExtensionName,
		TypedConfig: mustAny(&earlyheadermutationv3.HeaderMutation{Mutations: clientHeaderSanitizationMutations(entry)}),
	}}
}

// Repeat the strip before ExtAuth so paths that skip early mutation cannot
// introduce client-provided identities into the authorization request.
func buildClientIdentityStripFilter(entry bool) *hcmv3.HttpFilter {
	return &hcmv3.HttpFilter{
		Name: "envoy.filters.http.header_mutation",
		ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: mustAny(&headermutationv3.HeaderMutation{
			Mutations: &headermutationv3.Mutations{RequestMutations: clientHeaderSanitizationMutations(entry)},
		})},
	}
}

// The port-80 intranet proxy opens a TLS connection to the PROXY listener
// on the same node. Use the physical socket addresses: PROXY metadata can
// replace the apparent client and local addresses. Remote frpc connections
// on this listener and direct TLS on the public listener retain HTTPS.
const intranetForwardedProto = `function envoy_on_request(handle)
  local host = (handle:headers():get(":authority") or ""):lower()
  if not host:match("^[%w.-]+%.olares%.local$") then
    return
  end

  local stream = handle:streamInfo()
  local remote = stream:downstreamDirectRemoteAddress():match("^(.+):%d+$")
  local local_address = stream:downstreamDirectLocalAddress():match("^(.+):%d+$")
  if remote and remote == local_address then
    handle:headers():replace("x-forwarded-proto", "http")
  end
end
`

func buildIntranetForwardedProtoFilter() *hcmv3.HttpFilter {
	return &hcmv3.HttpFilter{
		Name: "envoy.filters.http.lua",
		ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: mustAny(&luav3.Lua{
			DefaultSourceCode: &corev3.DataSource{
				Specifier: &corev3.DataSource_InlineString{InlineString: intranetForwardedProto},
			},
		})},
	}
}

// mustAny marshals a proto.Message into an anypb.Any, panicking on error.
// All callers use well-known Envoy types whose type URLs are always registered,
// so a failure here indicates a programming error rather than a runtime condition.
func mustAny(m proto.Message) *anypb.Any {
	// xDS hashes the encoded resource, including the opaque bytes in Any.
	// Sort nested protobuf maps before packing so a no-op translation does
	// not publish a new version that Envoy can ACK without reloading.
	a := &anypb.Any{}
	if err := anypb.MarshalFrom(a, m, proto.MarshalOptions{Deterministic: true}); err != nil {
		panic(fmt.Sprintf("pack Envoy config %T: %v", m, err))
	}
	return a
}

type XdsTranslator struct {
	xdsIR        *message.XdsIR
	xdsResources *message.XdsResources
}

func New(xdsIR *message.XdsIR, xdsResources *message.XdsResources) *XdsTranslator {
	return &XdsTranslator{
		xdsIR:        xdsIR,
		xdsResources: xdsResources,
	}
}

func (t *XdsTranslator) Name() string { return "xds-translator" }

func (t *XdsTranslator) Start(ctx context.Context) error {
	klog.Info("xds-translator: starting")
	subscription := t.xdsIR.Subscribe(ctx)
	t.process(subscription)
	return nil
}

func (t *XdsTranslator) process(subscription <-chan watchable.Snapshot[string, *ir.Xds]) {
	first := true
	for snapshot := range subscription {
		if first {
			first = false
			for key, val := range snapshot.State {
				if val != nil {
					t.handleUpdate(key, val)
				}
			}
		}
		for _, update := range snapshot.Updates {
			if update.Delete {
				t.xdsResources.Delete(update.Key)
				continue
			}
			if update.Value != nil {
				t.handleUpdate(update.Key, update.Value)
			}
		}
	}
	klog.Info("xds-translator: subscription closed")
}

func (t *XdsTranslator) handleUpdate(key string, xdsIR *ir.Xds) {
	snapshot := t.Translate(xdsIR)

	if old, ok := t.xdsResources.Load(key); ok && old.Equal(snapshot) {
		klog.V(4).Infof("xds-translator: xDS unchanged for key %s, skipping", key)
		return
	}

	t.xdsResources.Store(key, snapshot)
	klog.Infof("xds-translator: published %d listeners, %d clusters, %d routes, %d secrets",
		len(snapshot.Listeners), len(snapshot.Clusters), len(snapshot.Routes), len(snapshot.Secrets))
}

func (t *XdsTranslator) Translate(xdsIR *ir.Xds) *message.XdsSnapshot {
	snap := &message.XdsSnapshot{}
	clusterSet := make(map[string]bool)

	// Build cluster map from IR
	clusterMap := make(map[string]*ir.ClusterIR)
	for _, c := range xdsIR.Clusters {
		clusterMap[c.Name] = c
	}

	// Build Secrets (SDS resources).
	// Certs are NOT embedded inline in the listener's TLS context.  Instead
	// they are served as separate Secret resources via the ADS/SDS stream and
	// referenced by name.  This means cert rotation only updates the Secret
	// resource; the Listener itself is unchanged → no Envoy listener drain.
	for _, s := range xdsIR.Secrets {
		if s.TrustedCA != "" {
			snap.Secrets = append(snap.Secrets, &tlsv3.Secret{
				Name: s.Name,
				Type: &tlsv3.Secret_ValidationContext{
					ValidationContext: &tlsv3.CertificateValidationContext{
						TrustedCa: &corev3.DataSource{
							Specifier: &corev3.DataSource_InlineString{InlineString: s.TrustedCA},
						},
					},
				},
			})
			continue
		}
		snap.Secrets = append(snap.Secrets, &tlsv3.Secret{
			Name: s.Name,
			Type: &tlsv3.Secret_TlsCertificate{
				TlsCertificate: &tlsv3.TlsCertificate{
					CertificateChain: &corev3.DataSource{
						Specifier: &corev3.DataSource_InlineString{InlineString: s.CertData},
					},
					PrivateKey: &corev3.DataSource{
						Specifier: &corev3.DataSource_InlineString{InlineString: s.KeyData},
					},
				},
			},
		})
	}

	// L4 listeners (HTTP redirect, etc.)
	for _, listenerIR := range xdsIR.Listeners {
		switch listenerIR.Protocol {
		case ir.ProtocolHTTP:
			l := buildHTTPRedirectListener(listenerIR)
			if l != nil {
				snap.Listeners = append(snap.Listeners, l)
			}
		case ir.ProtocolTLS:
			l, cls := buildTLSListener(listenerIR, clusterSet)
			if l != nil {
				snap.Listeners = append(snap.Listeners, l)
			}
			snap.Clusters = append(snap.Clusters, cls...)
		case ir.ProtocolTCP:
			l, cls := buildL4TCPListener(listenerIR, clusterSet)
			if l != nil {
				snap.Listeners = append(snap.Listeners, l)
			}
			snap.Clusters = append(snap.Clusters, cls...)
		case ir.ProtocolUDP:
			l, cls := buildL4UDPListener(listenerIR, clusterSet)
			if l != nil {
				snap.Listeners = append(snap.Listeners, l)
			}
			snap.Clusters = append(snap.Clusters, cls...)
		}
	}

	// L7 HTTPS listeners: group by (port, proxyProtocol) and merge into single Envoy listeners
	type listenerGroupKey struct {
		Port          uint32
		ProxyProtocol bool
	}
	groups := make(map[listenerGroupKey][]*ir.HTTPListenerIR)
	for _, l := range xdsIR.HTTPListeners {
		if l.IsRedirect {
			snap.Listeners = append(snap.Listeners, buildHTTPRedirectListenerFromHTTPIR(l))
			continue
		}
		key := listenerGroupKey{Port: l.Port, ProxyProtocol: l.ProxyProtocol}
		groups[key] = append(groups[key], l)
	}

	// Sort keys for deterministic output order.
	groupKeys := make([]listenerGroupKey, 0, len(groups))
	for gk := range groups {
		groupKeys = append(groupKeys, gk)
	}
	sort.Slice(groupKeys, func(i, j int) bool {
		if groupKeys[i].Port != groupKeys[j].Port {
			return groupKeys[i].Port < groupKeys[j].Port
		}
		return !groupKeys[i].ProxyProtocol
	})

	for _, gk := range groupKeys {
		l, rcs, cls := buildMultiUserHTTPSListener(gk.Port, gk.ProxyProtocol, groups[gk], clusterMap, clusterSet)
		if l != nil {
			snap.Listeners = append(snap.Listeners, l)
		}
		for _, rc := range rcs {
			snap.Routes = append(snap.Routes, rc)
		}
		snap.Clusters = append(snap.Clusters, cls...)
	}

	// Stream listeners
	for _, listenerIR := range xdsIR.StreamListeners {
		switch listenerIR.Protocol {
		case "tcp":
			l, cls := buildTCPStreamListener(listenerIR, clusterMap, clusterSet)
			if l != nil {
				snap.Listeners = append(snap.Listeners, l)
			}
			snap.Clusters = append(snap.Clusters, cls...)
		case "udp":
			l, cls := buildUDPStreamListener(listenerIR, clusterMap, clusterSet)
			if l != nil {
				snap.Listeners = append(snap.Listeners, l)
			}
			snap.Clusters = append(snap.Clusters, cls...)
		}
	}

	return snap
}

// buildMultiUserHTTPSListener merges all HTTPListenerIR entries that share the
// same (port, proxyProtocol) pair into a single Envoy listener. Each user gets
// one filter chain per ServerNameDomain, matched by SNI so that Envoy routes
// the connection to the correct per-user HCM (HTTP Connection Manager) and RDS
// route config without requiring separate listeners per user. A TLS inspector
// listener filter peeks at the ClientHello to extract the SNI before any filter
// chain is selected. If proxyProtocol is true, a PROXY protocol listener filter
// is prepended so the real client IP is available downstream.
// chainMatchKey returns a stable key describing a filter chain's matching rules
// (SNI server names plus source CIDRs). The second return value is false when
// the chain has no match criteria at all, in which case it must not be
// de-duplicated against other unmatched chains.
func chainMatchKey(httpIR *ir.HTTPListenerIR) (string, bool) {
	if len(httpIR.SNIMatches) == 0 && len(httpIR.SourceCIDRs) == 0 {
		return "", false
	}
	sni := append([]string(nil), httpIR.SNIMatches...)
	sort.Strings(sni)
	cidrs := append([]string(nil), httpIR.SourceCIDRs...)
	sort.Strings(cidrs)
	return "sni=[" + strings.Join(sni, ",") + "] src=[" + strings.Join(cidrs, ",") + "]", true
}

func buildMultiUserHTTPSListener(port uint32, proxyProtocol bool, httpListeners []*ir.HTTPListenerIR, clusterMap map[string]*ir.ClusterIR, clusterSet map[string]bool) (*listenerv3.Listener, []*routev3.RouteConfiguration, []cachetypes.Resource) {
	var filterChains []*listenerv3.FilterChain
	var routeConfigs []*routev3.RouteConfiguration
	var clusters []cachetypes.Resource

	listenerName := fmt.Sprintf("https_%d", port)
	if proxyProtocol {
		listenerName = fmt.Sprintf("https_pp_%d", port)
	}

	// Defensive SNI/source de-duplication. Envoy rejects an entire listener if
	// two filter chains declare identical matching rules (e.g. the same custom
	// domain configured twice). When that happens we keep the earliest-created
	// config and drop the later one, so adding a conflicting config never takes
	// down ports 443/444 nor steals the domain from the existing one.
	//
	// Pass 1: pick the winner per match key (earliest CreatedAt; ties keep the
	// first in iteration order). winnerIdx is keyed by match → slice index.
	winnerIdx := make(map[string]int)
	for i, httpIR := range httpListeners {
		key, matched := chainMatchKey(httpIR)
		if !matched {
			continue
		}
		if w, ok := winnerIdx[key]; !ok {
			winnerIdx[key] = i
		} else if httpIR.CreatedAt.Before(httpListeners[w].CreatedAt) {
			winnerIdx[key] = i
		}
	}

	for i, httpIR := range httpListeners {
		// Pass 2: drop any chain whose match is claimed by an earlier-created
		// (or, on ties, earlier-listed) chain.
		if key, matched := chainMatchKey(httpIR); matched {
			if winnerIdx[key] != i {
				klog.Warningf("xds-translator: listener %s: dropping filter chain %q with duplicate match (kept earlier-created %q): %s",
					listenerName, httpIR.Name, httpListeners[winnerIdx[key]].Name, key)
				continue
			}
		}

		routeConfigName := httpIR.Name + "_routes"

		// Build virtual hosts.
		//
		// Envoy rejects the ENTIRE RouteConfiguration ("Only unique values for
		// domains are permitted") if a domain appears on more than one virtual
		// host. A single misconfigured app — e.g. two apps sharing the same
		// custom third_level_domain or third_party_domain, or an app whose
		// third_level_domain collides with a system service — would otherwise
		// take the whole route table down and 404 every request for that user.
		//
		// Defensively de-duplicate domains within each route config. Domains are
		// claimed in descending Priority order (system services outrank apps and
		// custom domains, so a misconfigured app can never hijack auth/desktop/
		// wizard); within the same priority the earlier-declared virtual host
		// wins. Virtual hosts are still EMITTED in their original declaration
		// order; a virtual host left with no domains is skipped entirely.
		claimOrder := make([]int, len(httpIR.VirtualHosts))
		for i := range claimOrder {
			claimOrder[i] = i
		}
		sort.SliceStable(claimOrder, func(a, b int) bool {
			return httpIR.VirtualHosts[claimOrder[a]].Priority > httpIR.VirtualHosts[claimOrder[b]].Priority
		})
		keptDomains := make([][]string, len(httpIR.VirtualHosts))
		seenDomains := make(map[string]struct{}, len(httpIR.VirtualHosts))
		for _, idx := range claimOrder {
			vhIR := httpIR.VirtualHosts[idx]
			uniqueDomains := make([]string, 0, len(vhIR.Domains))
			for _, d := range vhIR.Domains {
				if _, dup := seenDomains[d]; dup {
					klog.Warningf("xds-translator: route %s: dropping duplicate domain %q from virtual host %q (already claimed by a higher-priority or earlier virtual host)", routeConfigName, d, vhIR.Name)
					continue
				}
				seenDomains[d] = struct{}{}
				uniqueDomains = append(uniqueDomains, d)
			}
			keptDomains[idx] = uniqueDomains
		}

		var virtualHosts []*routev3.VirtualHost
		for i, vhIR := range httpIR.VirtualHosts {
			if len(keptDomains[i]) == 0 {
				klog.Warningf("xds-translator: route %s: skipping virtual host %q with no unique domains", routeConfigName, vhIR.Name)
				continue
			}

			vh := translateVirtualHost(vhIR, clusterMap)
			vh.Domains = keptDomains[i]
			virtualHosts = append(virtualHosts, vh)

			for _, route := range vhIR.Routes {
				if route.Cluster != "" && !clusterSet[route.Cluster] {
					if c, ok := clusterMap[route.Cluster]; ok {
						clusterSet[route.Cluster] = true
						clusters = append(clusters, buildL7Cluster(c))
					}
				}
				if route.ExtAuth != nil && route.ExtAuth.Cluster != "" && !clusterSet[route.ExtAuth.Cluster] {
					if c, ok := clusterMap[route.ExtAuth.Cluster]; ok {
						clusterSet[route.ExtAuth.Cluster] = true
						clusters = append(clusters, buildL7Cluster(c))
					}
				}
			}
		}

		// Default virtual host
		if httpIR.DefaultResponse != nil {
			defaultRoutes := []*routev3.Route{}
			if httpIR.PingRoute {
				defaultRoutes = append(defaultRoutes, &routev3.Route{
					Name:  "ping",
					Match: &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Path{Path: "/ping"}},
					Action: &routev3.Route_DirectResponse{
						DirectResponse: &routev3.DirectResponseAction{
							Status: 200,
							Body:   &corev3.DataSource{Specifier: &corev3.DataSource_InlineString{InlineString: "pong"}},
						},
					},
					ResponseHeadersToAdd: []*corev3.HeaderValueOption{{
						Header:       &corev3.HeaderValue{Key: "content-type", Value: "text/plain"},
						AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
					}},
				})
			}

			defaultRoutes = append(defaultRoutes, &routev3.Route{
				Match: &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
				Action: &routev3.Route_DirectResponse{
					DirectResponse: &routev3.DirectResponseAction{
						Status: httpIR.DefaultResponse.Status,
						Body: &corev3.DataSource{
							Specifier: &corev3.DataSource_InlineString{InlineString: httpIR.DefaultResponse.Body},
						},
					},
				},
				ResponseHeadersToAdd: []*corev3.HeaderValueOption{{
					Header:       &corev3.HeaderValue{Key: "content-type", Value: "text/html; charset=utf-8"},
					AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
				}},
			})

			virtualHosts = append(virtualHosts, &routev3.VirtualHost{
				Name:    fmt.Sprintf("default_%s", httpIR.Name),
				Domains: []string{"*"},
				Routes:  defaultRoutes,
				TypedPerFilterConfig: map[string]*anypb.Any{
					"envoy.filters.http.ext_authz": mustAny(&extauthzv3.ExtAuthzPerRoute{
						Override: &extauthzv3.ExtAuthzPerRoute_Disabled{Disabled: true},
					}),
				},
				ResponseHeadersToAdd: []*corev3.HeaderValueOption{
					{Header: &corev3.HeaderValue{Key: "access-control-allow-headers", Value: "Accept, Content-Type, Accept-Encoding"}, AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD},
					{Header: &corev3.HeaderValue{Key: "access-control-allow-methods", Value: "GET, OPTIONS"}, AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD},
					{Header: &corev3.HeaderValue{Key: "access-control-allow-origin", Value: "*"}, AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD},
					robotsTagHeaderOption(),
				},
			})
		}

		routeConfig := &routev3.RouteConfiguration{
			Name:         routeConfigName,
			VirtualHosts: virtualHosts,
			RequestHeadersToAdd: []*corev3.HeaderValueOption{
				{Header: &corev3.HeaderValue{Key: "X-Forwarded-Host", Value: "%REQ(:AUTHORITY)%"}, AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD},
				{Header: &corev3.HeaderValue{Key: "X-Forwarded-Proto", Value: xForwardedProtoValue}, AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD},
				{Header: &corev3.HeaderValue{Key: "X-Real-IP", Value: "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"}, AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD},
				{Header: &corev3.HeaderValue{Key: "X-Original-Forwarded-For", Value: "%REQ(X-FORWARDED-FOR)%"}, AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD},
			},
			// Client identity forgeries are stripped in HCM early mutation + a
			// HeaderMutation filter before ExtAuth. RDS must not remove
			// x-bfl-user here: Authelia sets session identity via
			// AllowedUpstreamHeaders after allow, and a late RDS remove would
			// drop it. x-caller-appid stays (never reinjected on this path).
			MostSpecificHeaderMutationsWins: true,
			RequestHeadersToRemove:          spoofableAppIdentityHeadersToRemove(),
		}
		routeConfigs = append(routeConfigs, routeConfig)

		// Derive the per-user authelia cluster name from the well-known naming
		// convention and verify it actually exists in the cluster map.
		autheliaClusterName := fmt.Sprintf("authelia_backend_%s", httpIR.UserName)
		if _, ok := clusterMap[autheliaClusterName]; !ok {
			autheliaClusterName = ""
		}

		auth := clusterMap[autheliaClusterName]
		entry := auth != nil && auth.UpstreamMTLS != nil
		trustedHops := uint32(1)
		if entry {
			trustedHops = 0
			for _, v := range routeConfig.RequestHeadersToAdd {
				if v.Header.Key == "X-Original-Forwarded-For" {
					v.Header.Key = "X-Forwarded-For"
					v.Header.Value = "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"
				}
			}
		}
		// Build HTTP filters.
		//
		// The RBAC filter is always present (even for non-deny_all users).
		// With no rules it's a no-op (allows everything).  When a user
		// toggles deny_all, only the per-VH RBAC overrides in the RDS route
		// config change — the filter chain itself is byte-identical → no
		// Envoy listener drain on deny_all policy switch.
		//
		// RBAC runs before ext_authz so a source-CIDR deny does not call Authelia.
		httpFilters := []*hcmv3.HttpFilter{buildClientIdentityStripFilter(entry), buildDeviceSSOFilter()}
		if entry && proxyProtocol {
			httpFilters = append(httpFilters, buildIntranetForwardedProtoFilter())
		}
		httpFilters = append(httpFilters, &hcmv3.HttpFilter{
			Name:       "envoy.filters.http.rbac",
			ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: mustAny(&rbac_filterv3.RBAC{})},
		})
		extAuthzFilter := buildExtAuthzFilter(autheliaClusterName, clusterMap, httpIR.UserName)
		if extAuthzFilter != nil {
			httpFilters = append(httpFilters, extAuthzFilter)
		}

		httpFilters = append(httpFilters, &hcmv3.HttpFilter{
			Name: "envoy.filters.http.lua",
			ConfigType: &hcmv3.HttpFilter_TypedConfig{
				TypedConfig: mustAny(&luav3.Lua{
					DefaultSourceCode: &corev3.DataSource{
						Specifier: &corev3.DataSource_InlineString{InlineString: subFilterLuaScript},
					},
				}),
			},
		})

		httpFilters = append(httpFilters, &hcmv3.HttpFilter{
			Name:       wellknown.Router,
			ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: mustAny(&routerv3.Router{})},
		})

		hcm := &hcmv3.HttpConnectionManager{
			StatPrefix: httpIR.Name,
			RouteSpecifier: &hcmv3.HttpConnectionManager_Rds{
				Rds: &hcmv3.Rds{
					RouteConfigName: routeConfigName,
					ConfigSource: &corev3.ConfigSource{
						ResourceApiVersion: corev3.ApiVersion_V3,
						ConfigSourceSpecifier: &corev3.ConfigSource_Ads{
							Ads: &corev3.AggregatedConfigSource{},
						},
					},
				},
			},
			HttpFilters:                   httpFilters,
			EarlyHeaderMutationExtensions: buildEarlyClientIdentityStripExtensions(entry),
			UpgradeConfigs: []*hcmv3.HttpConnectionManager_UpgradeConfig{
				{UpgradeType: "websocket"},
				{UpgradeType: "tailscale-control-protocol"},
			},
			AccessLog:        []*accesslogv3.AccessLog{buildHTTPAccessLog()},
			UseRemoteAddress: wrapperspb.Bool(true),
			// Entry derives forwarding context from the connection.
			XffNumTrustedHops: trustedHops,
			StreamIdleTimeout: durationpb.New(httpStreamIdleTimeout),
			StripPortMode: &hcmv3.HttpConnectionManager_StripAnyHostPort{
				StripAnyHostPort: true,
			},
			CommonHttpProtocolOptions: &corev3.HttpProtocolOptions{
				IdleTimeout: durationpb.New(httpStreamIdleTimeout),
			},
		}

		hcmFilter := &listenerv3.Filter{
			Name:       wellknown.HTTPConnectionManager,
			ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: mustAny(hcm)},
		}

		// TLS context — reference the cert by SDS name instead of inline bytes.
		// The actual cert is delivered separately as a Secret resource via the
		// ADS stream.  When a cert rotates, only the Secret changes; the Listener
		// filter chain is unmodified → no Envoy listener drain on cert rotation.
		var transportSocket *corev3.TransportSocket
		if httpIR.TLSCert != nil {
			adsSource := &corev3.ConfigSource{
				ConfigSourceSpecifier: &corev3.ConfigSource_Ads{
					Ads: &corev3.AggregatedConfigSource{},
				},
				ResourceApiVersion: corev3.ApiVersion_V3,
			}
			tlsContext := &tlsv3.DownstreamTlsContext{
				CommonTlsContext: &tlsv3.CommonTlsContext{
					TlsCertificateSdsSecretConfigs: []*tlsv3.SdsSecretConfig{{
						Name:      httpIR.TLSCert.Name,
						SdsConfig: adsSource,
					}},
					AlpnProtocols: []string{"h2", "http/1.1"},
				},
			}
			transportSocket = &corev3.TransportSocket{
				Name:       "envoy.transport_sockets.tls",
				ConfigType: &corev3.TransportSocket_TypedConfig{TypedConfig: mustAny(tlsContext)},
			}
		}

		fc := &listenerv3.FilterChain{
			Name:            httpIR.Name,
			Filters:         []*listenerv3.Filter{hcmFilter},
			TransportSocket: transportSocket,
		}

		if len(httpIR.SNIMatches) > 0 || len(httpIR.SourceCIDRs) > 0 {
			match := &listenerv3.FilterChainMatch{}
			if len(httpIR.SNIMatches) > 0 {
				match.ServerNames = httpIR.SNIMatches
			}
			if len(httpIR.SourceCIDRs) > 0 {
				for _, cidr := range httpIR.SourceCIDRs {
					prefix, err := parseCIDR(cidr)
					if err != nil {
						klog.Warningf("xds-translator: parse CIDR %q: %v", cidr, err)
						continue
					}
					match.SourcePrefixRanges = append(match.SourcePrefixRanges, prefix)
				}
			}
			fc.FilterChainMatch = match
		}

		filterChains = append(filterChains, fc)

		// Ensure authelia cluster is built
		if autheliaClusterName != "" && !clusterSet[autheliaClusterName] {
			if c, ok := clusterMap[autheliaClusterName]; ok {
				clusterSet[autheliaClusterName] = true
				clusters = append(clusters, buildL7Cluster(c))
			}
		}
	}

	// Listener filters
	var listenerFilters []*listenerv3.ListenerFilter
	if proxyProtocol {
		listenerFilters = append(listenerFilters, &listenerv3.ListenerFilter{
			Name:       "envoy.filters.listener.proxy_protocol",
			ConfigType: &listenerv3.ListenerFilter_TypedConfig{TypedConfig: mustAny(&proxyprotocolv3.ProxyProtocol{})},
		})
	}
	listenerFilters = append(listenerFilters, &listenerv3.ListenerFilter{
		Name:       "envoy.filters.listener.tls_inspector",
		ConfigType: &listenerv3.ListenerFilter_TypedConfig{TypedConfig: mustAny(&tlsinspectorv3.TlsInspector{})},
	})

	listener := &listenerv3.Listener{
		Name: listenerName,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address:       "0.0.0.0",
					PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: port},
				},
			},
		},
		FilterChains:                  filterChains,
		ListenerFilters:               listenerFilters,
		PerConnectionBufferLimitBytes: wrapperspb.UInt32(32768),
	}

	return listener, routeConfigs, clusters
}

// translateVirtualHost converts a VirtualHostIR into an Envoy VirtualHost.
// It attaches per-route Lua filter metadata for window.pushState injection and
// language tag insertion, sets CORS response headers, injects an OIDC
// Set-Cookie header when EnableOIDC is true, and disables ext_authz at the
// virtual-host level (routes that require auth re-enable it via per-route
// TypedPerFilterConfig). If SourceCIDRs is non-empty, an RBAC per-route
// override is added to restrict traffic to those CIDRs (deny_all mode).
func translateVirtualHost(vhIR *ir.VirtualHostIR, clusterMap map[string]*ir.ClusterIR) *routev3.VirtualHost {
	vh := &routev3.VirtualHost{
		Name:    vhIR.Name,
		Domains: vhIR.Domains,
	}

	var subFilterMeta *corev3.Metadata
	if vhIR.EnableWindowPushState || vhIR.Language != "" {
		fields := map[string]*structpb.Value{}
		if vhIR.EnableWindowPushState {
			fields["pushstate"] = structpb.NewStringValue("true")
		}
		if vhIR.Language != "" {
			fields["language"] = structpb.NewStringValue(vhIR.Language)
		}
		subFilterMeta = &corev3.Metadata{
			FilterMetadata: map[string]*structpb.Struct{
				"envoy.filters.http.lua": {Fields: fields},
			},
		}
	}

	for _, routeIR := range vhIR.Routes {
		route := translateRoute(routeIR, clusterMap)
		if subFilterMeta != nil && route.GetDirectResponse() == nil {
			route.Metadata = subFilterMeta
		}
		vh.Routes = append(vh.Routes, route)
	}

	if vhIR.EnableOIDC && vhIR.UserZone != "" {
		vh.ResponseHeadersToAdd = append(vh.ResponseHeadersToAdd, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: "Set-Cookie", Value: fmt.Sprintf("prev-host=%%REQ(:AUTHORITY)%%;Domain=.%s;Path=/;", vhIR.UserZone)},
			AppendAction: corev3.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD,
		})
	}

	// Platform hosts must not be indexed. App custom-domain vhosts keep
	// whatever robots policy the upstream app emits.
	if !vhIR.IsCustomDomain {
		vh.ResponseHeadersToAdd = append(vh.ResponseHeadersToAdd, robotsTagHeaderOption())
	}

	// Fileserver vhosts (files apps) need Envoy-level CORS because
	// the upstream files nginx + backend do not emit any Access-Control-* on
	// the /api/preview/*, /api/raw/*, /videos/* and similar routes that
	// Capacitor / browser clients hit cross-origin.
	if vhIR.IsFileserver {
		vh.ResponseHeadersToAdd = append(vh.ResponseHeadersToAdd,
			&corev3.HeaderValueOption{
				Header: &corev3.HeaderValue{
					Key:   "access-control-allow-headers",
					Value: "access-control-allow-headers,access-control-allow-methods,access-control-allow-origin,content-type,x-auth,x-unauth-error,x-authorization,x-archive-password"},
				AppendAction: corev3.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD,
			},
			&corev3.HeaderValueOption{
				Header:       &corev3.HeaderValue{Key: "access-control-allow-methods", Value: "PUT, GET, DELETE, POST, OPTIONS"},
				AppendAction: corev3.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD,
			},
			&corev3.HeaderValueOption{
				Header:       &corev3.HeaderValue{Key: "access-control-allow-origin", Value: "*"},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
		)
	}

	vh.TypedPerFilterConfig = map[string]*anypb.Any{
		"envoy.filters.http.ext_authz": mustAny(&extauthzv3.ExtAuthzPerRoute{
			Override: &extauthzv3.ExtAuthzPerRoute_Disabled{Disabled: true},
		}),
	}

	if vhIR.StripDeviceSSO {
		vh.TypedPerFilterConfig[deviceSSOFilter] = mustAny(&luav3.LuaPerRoute{
			Override: &luav3.LuaPerRoute_Name{Name: deviceSSOFilter},
		})
	}

	if len(vhIR.SourceCIDRs) > 0 {
		vh.TypedPerFilterConfig["envoy.filters.http.rbac"] = mustAny(buildRBACPerRouteFromCIDRs(vhIR.SourceCIDRs))
	}

	return vh
}

// translateRoute converts an HTTPRouteIR into an Envoy Route.
// Path matching priority: PathExact > PathRegex > PathPrefix (default "/").
// For direct-response routes the action is set immediately and the function
// returns early. For proxy routes a RouteAction with configurable timeout is
// built; WebSocket and tailscale-control-protocol upgrade configs are added
// when WebSocketUpgrade is true. Request headers from the IR map are added in
// sorted key order for deterministic output. If ExtAuth is set and not
// disabled, a per-route TypedPerFilterConfig enables the ext_authz check for
// that route.
func translateRoute(routeIR *ir.HTTPRouteIR, clusterMap map[string]*ir.ClusterIR) *routev3.Route {
	route := &routev3.Route{
		Name: routeIR.Name,
	}

	match := &routev3.RouteMatch{}
	if routeIR.PathExact != "" {
		match.PathSpecifier = &routev3.RouteMatch_Path{Path: routeIR.PathExact}
	} else if routeIR.PathRegex != "" {
		match.PathSpecifier = &routev3.RouteMatch_SafeRegex{
			SafeRegex: &matcherv3.RegexMatcher{Regex: routeIR.PathRegex},
		}
	} else {
		pfx := routeIR.PathPrefix
		if pfx == "" {
			pfx = "/"
		}
		match.PathSpecifier = &routev3.RouteMatch_Prefix{Prefix: pfx}
	}
	for _, hm := range routeIR.HeaderMatches {
		header := &routev3.HeaderMatcher{Name: hm.Name}
		switch {
		case hm.SafeRegex != "":
			header.HeaderMatchSpecifier = &routev3.HeaderMatcher_StringMatch{
				StringMatch: &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_SafeRegex{
						SafeRegex: &matcherv3.RegexMatcher{Regex: hm.SafeRegex},
					},
				},
			}
		case hm.Exact != "":
			header.HeaderMatchSpecifier = &routev3.HeaderMatcher_StringMatch{
				StringMatch: &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_Exact{Exact: hm.Exact},
				},
			}
		default:
			continue
		}
		match.Headers = append(match.Headers, header)
	}
	route.Match = match

	if routeIR.RedirectScheme != "" {
		route.Action = &routev3.Route_Redirect{Redirect: &routev3.RedirectAction{
			SchemeRewriteSpecifier: &routev3.RedirectAction_SchemeRedirect{SchemeRedirect: routeIR.RedirectScheme},
			ResponseCode:           routev3.RedirectAction_TEMPORARY_REDIRECT,
		}}
		return route
	}

	if routeIR.DirectResponse != nil {
		if contentType := routeIR.DirectResponse.ContentType; contentType != "" {
			route.ResponseHeadersToAdd = []*corev3.HeaderValueOption{{
				Header:       &corev3.HeaderValue{Key: "content-type", Value: contentType},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			}}
		}
		route.Action = &routev3.Route_DirectResponse{
			DirectResponse: &routev3.DirectResponseAction{
				Status: routeIR.DirectResponse.Status,
				Body: &corev3.DataSource{
					Specifier: &corev3.DataSource_InlineString{InlineString: routeIR.DirectResponse.Body},
				},
			},
		}
		return route
	}

	routeAction := &routev3.RouteAction{
		ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: routeIR.Cluster},
		Timeout:          durationpb.New(routeTimeout),
	}

	// Registry blobs stream until completion and are bounded by the HCM's stream idle timeout.
	if routeIR.DisableRequestTimeout {
		routeAction.Timeout = durationpb.New(0)
	}

	if routeIR.WebSocketUpgrade {
		routeAction.UpgradeConfigs = []*routev3.RouteAction_UpgradeConfig{
			{UpgradeType: "websocket"},
			{UpgradeType: "tailscale-control-protocol"},
		}
	}

	route.Action = &routev3.Route_Route{Route: routeAction}

	if len(routeIR.RequestHeaders) > 0 {
		keys := make([]string, 0, len(routeIR.RequestHeaders))
		for k := range routeIR.RequestHeaders {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			route.RequestHeadersToAdd = append(route.RequestHeadersToAdd, &corev3.HeaderValueOption{
				Header:       &corev3.HeaderValue{Key: k, Value: routeIR.RequestHeaders[k]},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			})
		}
	}

	if routeIR.ExtAuth != nil && !routeIR.ExtAuth.Disabled {
		checkSettings := &extauthzv3.CheckSettings{}
		// CheckSettings.http_service overrides the entire filter-level HttpService.
		path, policyHost := routeIR.ExtAuth.PathPrefix, routeIR.ExtAuth.PolicyHost
		if policyHost != "" || (path != "" && path != autheliaVerifyPathPrefix) {
			if c, ok := clusterMap[routeIR.ExtAuth.Cluster]; ok && c.Host != "" {
				userName := routeIR.RequestHeaders["X-BFL-USER"]
				if policyHost != "" {
					userName = strings.TrimPrefix(routeIR.ExtAuth.Cluster, "authelia_backend_")
				}
				checkSettings.ServiceOverride = &extauthzv3.CheckSettings_HttpService{
					HttpService: buildAutheliaHttpService(routeIR.ExtAuth.Cluster, c, path, userName, policyHost),
				}
			}
		}
		route.TypedPerFilterConfig = map[string]*anypb.Any{
			"envoy.filters.http.ext_authz": mustAny(&extauthzv3.ExtAuthzPerRoute{
				Override: &extauthzv3.ExtAuthzPerRoute_CheckSettings{
					CheckSettings: checkSettings,
				},
			}),
		}
	}

	if routeIR.RegistryRealm != "" {
		if route.TypedPerFilterConfig == nil {
			route.TypedPerFilterConfig = make(map[string]*anypb.Any)
		}
		route.TypedPerFilterConfig["envoy.filters.http.lua"] = mustAny(&luav3.LuaPerRoute{
			Override: &luav3.LuaPerRoute_SourceCode{SourceCode: &corev3.DataSource{
				Specifier: &corev3.DataSource_InlineString{
					InlineString: fmt.Sprintf("local registry_realm = %q\n%s", routeIR.RegistryRealm, registryRealmLuaScript),
				},
			}},
		})
	}

	if routeIR.BypassSourceCIDR {
		if route.TypedPerFilterConfig == nil {
			route.TypedPerFilterConfig = make(map[string]*anypb.Any)
		}
		route.TypedPerFilterConfig["envoy.filters.http.rbac"] = mustAny(buildAllowAllRBACPerRoute())
	}

	return route
}

// buildExtAuthzFilter constructs the envoy.filters.http.ext_authz HTTP filter
// that delegates authorization decisions to the per-user Authelia instance.
// Returns nil when autheliaClusterName is empty (no Authelia available for
// this user) so the caller can skip adding the filter entirely.
//
// The filter is configured in HTTP service mode pointing at the Authelia
// cluster. Selected request headers (host, authorization, cookie, etc.) are
// forwarded to Authelia via AllowedHeaders; Authelia's response headers
// prefixed with "remote-" or "authelia-" are propagated upstream, and
// "set-cookie" is forwarded back to the client on both allow and deny.
// FailureModeAllow is false so a broken Authelia causes requests to be denied
// rather than passed through. ClearRouteCache is false because auth decisions
// do not change the selected route.
func buildExtAuthzFilter(autheliaClusterName string, clusterMap map[string]*ir.ClusterIR, userName string) *hcmv3.HttpFilter {
	if autheliaClusterName == "" {
		return nil
	}
	clusterIR, ok := clusterMap[autheliaClusterName]
	if !ok {
		return nil
	}

	extAuthz := &extauthzv3.ExtAuthz{
		Services: &extauthzv3.ExtAuthz_HttpService{
			HttpService: buildAutheliaHttpService(autheliaClusterName, clusterIR, autheliaVerifyPathPrefix, userName, ""),
		},
		// AllowedHeaders is filter-level (not part of HttpService); per-route
		// CheckSettings.http_service does not override it.
		AllowedHeaders:      autheliaAllowedHeaders,
		TransportApiVersion: corev3.ApiVersion_V3,
		FailureModeAllow:    false,
		ClearRouteCache:     false,
	}

	return &hcmv3.HttpFilter{
		Name:       "envoy.filters.http.ext_authz",
		ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: mustAny(extAuthz)},
	}
}

// Shared Authelia ext_authz pieces used by both the filter-level HttpService
// and per-route CheckSettings overrides. AllowedHeaders stays filter-only.
var (
	autheliaAllowedUpstreamHeaders = &matcherv3.ListStringMatcher{
		Patterns: []*matcherv3.StringMatcher{
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "authorization"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "proxy-authorization"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "x-bfl-user"}},
			{MatchPattern: &matcherv3.StringMatcher_Prefix{Prefix: "remote-"}},
			{MatchPattern: &matcherv3.StringMatcher_Prefix{Prefix: "authelia-"}},
		},
	}
	autheliaAllowedClientHeaders = &matcherv3.ListStringMatcher{
		Patterns: []*matcherv3.StringMatcher{
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "set-cookie"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "location"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "www-authenticate"}},
		},
	}
	autheliaAllowedClientHeadersOnSuccess = &matcherv3.ListStringMatcher{
		Patterns: []*matcherv3.StringMatcher{
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "set-cookie"}},
		},
	}
	autheliaAllowedHeaders = &matcherv3.ListStringMatcher{
		Patterns: []*matcherv3.StringMatcher{
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "host"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "authorization"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "proxy-authorization"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "accept"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "cookie"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "x-authorization"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "x-forwarded-for"}},
			{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "x-unauth-error"}},
		},
	}
)

func autheliaAuthorizationRequest(userName, policyHost string) *extauthzv3.AuthorizationRequest {
	originalURL, forwardedHost, forwardedURI := xOriginalURLValue, "%REQ(:AUTHORITY)%", "%REQ(:PATH)%"
	if policyHost != "" {
		originalURL, forwardedHost, forwardedURI = "https://"+policyHost+"/", policyHost, "/"
	}
	return &extauthzv3.AuthorizationRequest{
		HeadersToAdd: []*corev3.HeaderValue{
			{Key: "X-Forwarded-Proto", Value: xForwardedProtoValue},
			// Authelia ForwardAuth/Verify uses these for the post-login rd=
			// target. Values are Envoy formatters evaluated from the original
			// downstream request (not the /api/verify/<path> check URI).
			{Key: "X-Original-URL", Value: originalURL},
			{Key: "X-Forwarded-Uri", Value: forwardedURI},
			{Key: "X-Forwarded-Host", Value: forwardedHost},
			{Key: "X-Original-Method", Value: "%REQ(:METHOD)%"},
			{Key: "X-Forwarded-Method", Value: "%REQ(:METHOD)%"},
			{Key: "X-BFL-USER", Value: userName},
		},
	}
}

func autheliaAuthorizationResponse() *extauthzv3.AuthorizationResponse {
	return &extauthzv3.AuthorizationResponse{
		AllowedUpstreamHeaders:        autheliaAllowedUpstreamHeaders,
		AllowedClientHeaders:          autheliaAllowedClientHeaders,
		AllowedClientHeadersOnSuccess: autheliaAllowedClientHeadersOnSuccess,
	}
}

// buildAutheliaHttpService builds Authelia HttpService for the filter default
// and per-route CheckSettings overrides. Envoy replaces the filter HttpService
// entirely when CheckSettings.http_service is set, so PathPrefix overrides must
// carry the same AuthorizationRequest/Response as buildExtAuthzFilter.
func buildAutheliaHttpService(clusterName string, cluster *ir.ClusterIR, pathPrefix, userName, policyHost string) *extauthzv3.HttpService {
	uri := "http://" + cluster.Host
	request := autheliaAuthorizationRequest(userName, policyHost)
	response := autheliaAuthorizationResponse()
	if cluster.UpstreamMTLS != nil || strings.HasPrefix(pathPrefix, "/api/verify/v2/") {
		headers := request.HeadersToAdd[:0]
		for _, header := range request.HeadersToAdd {
			if !strings.EqualFold(header.Key, "X-BFL-USER") {
				headers = append(headers, header)
			}
		}
		request.HeadersToAdd = headers
	}
	if cluster.UpstreamMTLS != nil {
		uri = fmt.Sprintf("https://%s:%d", cluster.Host, cluster.Port)
		// Only the authenticated Entry channel may replace these credentials.
		patterns := autheliaAllowedUpstreamHeaders.Patterns
		response.AllowedUpstreamHeaders = &matcherv3.ListStringMatcher{
			Patterns: append(patterns[:len(patterns):len(patterns)],
				&matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "cookie"}},
				&matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "x-olares-client-auth"}}),
		}
		request.HeadersToAdd = append(request.HeadersToAdd, &corev3.HeaderValue{Key: "X-Forwarded-For", Value: "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"}, &corev3.HeaderValue{Key: "X-Real-IP", Value: "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"})
	}
	return &extauthzv3.HttpService{
		ServerUri: &corev3.HttpUri{
			Uri:              uri,
			HttpUpstreamType: &corev3.HttpUri_Cluster{Cluster: clusterName},
			Timeout:          durationpb.New(15 * time.Second),
		},
		PathPrefix:            pathPrefix,
		AuthorizationRequest:  request,
		AuthorizationResponse: response,
	}
}

// buildRBACPerRouteFromCIDRs returns an RBACPerRoute config that only allows
// traffic from the given CIDRs.  This is used for deny_all users: their
// restricted VHs get this per-VH override so that only VPN / local traffic
// can reach them, while allowed VHs inherit the default (no RBAC = allow all).
//
// The RBAC policy uses remote_ip (not direct_remote_ip) so it works correctly
// with proxy protocol — remote_ip reflects the real client IP after Envoy's
// use_remote_address + proxy protocol processing.
func buildRBACPerRouteFromCIDRs(cidrs []string) *rbac_filterv3.RBACPerRoute {
	var principals []*rbac_configv3.Principal
	for _, cidr := range cidrs {
		prefix, err := parseCIDR(cidr)
		if err != nil {
			klog.Warningf("xds-translator: RBAC parseCIDR %q: %v", cidr, err)
			continue
		}
		principals = append(principals, &rbac_configv3.Principal{
			Identifier: &rbac_configv3.Principal_RemoteIp{
				RemoteIp: prefix,
			},
		})
	}

	return &rbac_filterv3.RBACPerRoute{
		Rbac: &rbac_filterv3.RBAC{
			Rules: &rbac_configv3.RBAC{
				Action: rbac_configv3.RBAC_ALLOW,
				Policies: map[string]*rbac_configv3.Policy{
					"allow_cidrs": {
						Permissions: []*rbac_configv3.Permission{{
							Rule: &rbac_configv3.Permission_Any{Any: true},
						}},
						Principals: principals,
					},
				},
			},
		},
	}
}

func buildAllowAllRBACPerRoute() *rbac_filterv3.RBACPerRoute {
	return &rbac_filterv3.RBACPerRoute{
		Rbac: &rbac_filterv3.RBAC{
			Rules: &rbac_configv3.RBAC{
				Action: rbac_configv3.RBAC_ALLOW,
				Policies: map[string]*rbac_configv3.Policy{
					"allow_all": {
						Permissions: []*rbac_configv3.Permission{{
							Rule: &rbac_configv3.Permission_Any{Any: true},
						}},
						Principals: []*rbac_configv3.Principal{{
							Identifier: &rbac_configv3.Principal_Any{Any: true},
						}},
					},
				},
			},
		},
	}
}

// buildHTTPRedirectListener creates an Envoy listener (from a ListenerIR) that
// issues a 301 HTTP→HTTPS redirect for every request. It is used for the plain
// HTTP port (typically 81) that the L4 IR layer emits as ProtocolHTTP.
// Returns nil when the IR carries no HTTPRedirect directive.
func buildHTTPRedirectListener(listenerIR *ir.ListenerIR) *listenerv3.Listener {
	if listenerIR.HTTPRedirect == nil {
		return nil
	}

	routeConfig := &routev3.RouteConfiguration{
		Name: listenerIR.Name + "_routes",
		VirtualHosts: []*routev3.VirtualHost{{
			Name:    "redirect",
			Domains: []string{"*"},
			Routes: []*routev3.Route{{
				Match: &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
				Action: &routev3.Route_Redirect{
					Redirect: &routev3.RedirectAction{
						SchemeRewriteSpecifier: &routev3.RedirectAction_HttpsRedirect{HttpsRedirect: true},
						ResponseCode:           routev3.RedirectAction_MOVED_PERMANENTLY,
					},
				},
			}},
		}},
	}

	hcm := &hcmv3.HttpConnectionManager{
		StatPrefix: listenerIR.Name,
		RouteSpecifier: &hcmv3.HttpConnectionManager_RouteConfig{
			RouteConfig: routeConfig,
		},
		StreamIdleTimeout: durationpb.New(httpStreamIdleTimeout),
		HttpFilters: []*hcmv3.HttpFilter{{
			Name:       wellknown.Router,
			ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: mustAny(&routerv3.Router{})},
		}},
		InternalAddressConfig: &hcmv3.HttpConnectionManager_InternalAddressConfig{},
	}

	return &listenerv3.Listener{
		Name: listenerIR.Name,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address:       listenerIR.Address,
					PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: listenerIR.Port},
				},
			},
		},
		FilterChains: []*listenerv3.FilterChain{{
			Filters: []*listenerv3.Filter{{
				Name:       wellknown.HTTPConnectionManager,
				ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: mustAny(hcm)},
			}},
		}},
	}
}

// buildHTTPRedirectListenerFromHTTPIR creates an Envoy listener (from an
// HTTPListenerIR marked IsRedirect) that issues a 301 HTTP→HTTPS redirect for
// every request. This variant accepts the higher-level HTTPListenerIR instead
// of the raw ListenerIR so it can be used directly from the HTTPS listener
// grouping loop.
func buildHTTPRedirectListenerFromHTTPIR(listenerIR *ir.HTTPListenerIR) *listenerv3.Listener {
	routeConfig := &routev3.RouteConfiguration{
		Name: listenerIR.Name + "_routes",
		VirtualHosts: []*routev3.VirtualHost{{
			Name:    "redirect",
			Domains: []string{"*"},
			Routes: []*routev3.Route{{
				Match: &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
				Action: &routev3.Route_Redirect{
					Redirect: &routev3.RedirectAction{
						SchemeRewriteSpecifier: &routev3.RedirectAction_HttpsRedirect{HttpsRedirect: true},
						ResponseCode:           routev3.RedirectAction_MOVED_PERMANENTLY,
					},
				},
			}},
		}},
	}

	hcm := &hcmv3.HttpConnectionManager{
		StatPrefix:     listenerIR.Name,
		RouteSpecifier: &hcmv3.HttpConnectionManager_RouteConfig{RouteConfig: routeConfig},
		HttpFilters: []*hcmv3.HttpFilter{{
			Name:       wellknown.Router,
			ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: mustAny(&routerv3.Router{})},
		}},
	}

	return &listenerv3.Listener{
		Name: listenerIR.Name,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address:       listenerIR.Address,
					PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: listenerIR.Port},
				},
			},
		},
		FilterChains: []*listenerv3.FilterChain{{
			Filters: []*listenerv3.Filter{{
				Name:       wellknown.HTTPConnectionManager,
				ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: mustAny(hcm)},
			}},
		}},
	}
}

// buildTLSListener creates an Envoy TLS passthrough listener from a ListenerIR
// with Protocol=TLS. Each RouteIR becomes a separate filter chain; SNI and
// source-prefix ranges on the route are translated into FilterChainMatch
// criteria so Envoy selects the correct chain without terminating TLS itself.
// Optional ProxyProtocol and TLSInspector listener filters are added according
// to the IR flags. L4 STRICT_DNS clusters are built for each unique
// destination and returned alongside the listener.
func buildTLSListener(listenerIR *ir.ListenerIR, clusterSet map[string]bool) (*listenerv3.Listener, []cachetypes.Resource) {
	var filterChains []*listenerv3.FilterChain
	var clusters []cachetypes.Resource

	for _, route := range listenerIR.Routes {
		if route.Destination == nil {
			continue
		}

		clusterName := route.Destination.Name
		if !clusterSet[clusterName] {
			clusterSet[clusterName] = true
			clusters = append(clusters, buildL4Cluster(route.Destination, route.ProxyProtocolUpstream))
		}

		fc := buildFilterChain(route, clusterName)
		filterChains = append(filterChains, fc)
	}

	var listenerFilters []*listenerv3.ListenerFilter
	if listenerIR.ProxyProtocol {
		listenerFilters = append(listenerFilters, &listenerv3.ListenerFilter{
			Name:       "envoy.filters.listener.proxy_protocol",
			ConfigType: &listenerv3.ListenerFilter_TypedConfig{TypedConfig: mustAny(&proxyprotocolv3.ProxyProtocol{})},
		})
	}
	if listenerIR.TLSInspector {
		listenerFilters = append(listenerFilters, &listenerv3.ListenerFilter{
			Name:       "envoy.filters.listener.tls_inspector",
			ConfigType: &listenerv3.ListenerFilter_TypedConfig{TypedConfig: mustAny(&tlsinspectorv3.TlsInspector{})},
		})
	}

	listener := &listenerv3.Listener{
		Name: listenerIR.Name,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address:       listenerIR.Address,
					PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: listenerIR.Port},
				},
			},
		},
		FilterChains:    filterChains,
		ListenerFilters: listenerFilters,
	}

	return listener, clusters
}

// buildFilterChain builds a single Envoy FilterChain for a TLS-passthrough
// route. The chain contains a TCP proxy filter forwarding traffic to
// clusterName with an idle timeout and access logging. If the RouteIR carries
// SNI patterns or source CIDR ranges, a FilterChainMatch is set so that Envoy
// only selects this chain when the connection attributes match.
func buildFilterChain(route *ir.RouteIR, clusterName string) *listenerv3.FilterChain {
	tcpProxy := &tcpproxyv3.TcpProxy{
		StatPrefix:       route.Name,
		ClusterSpecifier: &tcpproxyv3.TcpProxy_Cluster{Cluster: clusterName},
		IdleTimeout:      durationpb.New(tcpIdleTimeout),
		AccessLog:        []*accesslogv3.AccessLog{buildTCPAccessLog()},
	}

	fc := &listenerv3.FilterChain{
		Name: route.Name,
		Filters: []*listenerv3.Filter{{
			Name:       wellknown.TCPProxy,
			ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: mustAny(tcpProxy)},
		}},
	}

	if len(route.SNIMatches) > 0 || len(route.SourcePrefixRanges) > 0 {
		match := &listenerv3.FilterChainMatch{}
		if len(route.SNIMatches) > 0 {
			match.ServerNames = route.SNIMatches
		}
		if len(route.SourcePrefixRanges) > 0 {
			for _, cidr := range route.SourcePrefixRanges {
				prefix, err := parseCIDR(cidr)
				if err != nil {
					klog.Warningf("xds-translator: parse CIDR %q: %v", cidr, err)
					continue
				}
				match.SourcePrefixRanges = append(match.SourcePrefixRanges, prefix)
			}
		}
		fc.FilterChainMatch = match
	}

	return fc
}

// buildTCPStreamListener creates an Envoy TCP listener for a user-declared
// stream port (protocol="tcp"). Unlike TLS passthrough listeners there is no
// SNI matching — all traffic arriving on the port is forwarded to the single
// upstream cluster via a TCP proxy filter. The cluster is built as an L7
// (STRICT_DNS) cluster so Kubernetes DNS resolution is used. This listener is
// used for raw TCP services such as game servers or custom TCP protocols
// exposed through the proxy.
func buildTCPStreamListener(listenerIR *ir.StreamListenerIR, clusterMap map[string]*ir.ClusterIR, clusterSet map[string]bool) (*listenerv3.Listener, []cachetypes.Resource) {
	var clusters []cachetypes.Resource
	if !clusterSet[listenerIR.Cluster] {
		if c, ok := clusterMap[listenerIR.Cluster]; ok {
			clusterSet[c.Name] = true
			clusters = append(clusters, buildL7Cluster(c))
		}
	}

	tcpProxy := &tcpproxyv3.TcpProxy{
		StatPrefix:       listenerIR.Name,
		ClusterSpecifier: &tcpproxyv3.TcpProxy_Cluster{Cluster: listenerIR.Cluster},
		IdleTimeout:      durationpb.New(tcpIdleTimeout),
		AccessLog:        []*accesslogv3.AccessLog{buildTCPAccessLog()},
	}

	return &listenerv3.Listener{
		Name: listenerIR.Name,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address:       listenerIR.Address,
					PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: listenerIR.Port},
				},
			},
		},
		FilterChains: []*listenerv3.FilterChain{{
			Filters: []*listenerv3.Filter{{
				Name:       wellknown.TCPProxy,
				ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: mustAny(tcpProxy)},
			}},
		}},
	}, clusters
}

// buildUDPStreamListener creates an Envoy UDP listener for a user-declared
// stream port (protocol="udp"). Envoy models UDP listeners differently from
// TCP: the udp_proxy filter is placed inside a ListenerFilter (not a
// FilterChain), and the socket address must specify Protocol=UDP. The upstream
// cluster is built as an L7 (STRICT_DNS) cluster identical to the TCP stream
// case.
func buildUDPStreamListener(listenerIR *ir.StreamListenerIR, clusterMap map[string]*ir.ClusterIR, clusterSet map[string]bool) (*listenerv3.Listener, []cachetypes.Resource) {
	var clusters []cachetypes.Resource
	if !clusterSet[listenerIR.Cluster] {
		if c, ok := clusterMap[listenerIR.Cluster]; ok {
			clusterSet[c.Name] = true
			clusters = append(clusters, buildL7Cluster(c))
		}
	}

	udpProxy := &udpproxyv3.UdpProxyConfig{
		StatPrefix:     listenerIR.Name,
		RouteSpecifier: &udpproxyv3.UdpProxyConfig_Cluster{Cluster: listenerIR.Cluster},
	}

	return &listenerv3.Listener{
		Name: listenerIR.Name,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address:       listenerIR.Address,
					Protocol:      corev3.SocketAddress_UDP,
					PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: listenerIR.Port},
				},
			},
		},
		ListenerFilters: []*listenerv3.ListenerFilter{{
			Name:       "envoy.filters.udp_listener.udp_proxy",
			ConfigType: &listenerv3.ListenerFilter_TypedConfig{TypedConfig: mustAny(udpProxy)},
		}},
		UdpListenerConfig: &listenerv3.UdpListenerConfig{},
	}, clusters
}

// buildL4TCPListener creates an Envoy TCP listener from a ListenerIR with
// Protocol=TCP. Each RouteIR becomes a separate named FilterChain containing a
// TCP proxy filter; the chains are differentiated by the route name rather than
// by SNI or source IP (no FilterChainMatch is set). This is used for plain TCP
// forwarding where TLS inspection is not required, e.g. internal service
// tunnels. L4 STRICT_DNS clusters are built for each unique destination.
func buildL4TCPListener(listenerIR *ir.ListenerIR, clusterSet map[string]bool) (*listenerv3.Listener, []cachetypes.Resource) {
	var filterChains []*listenerv3.FilterChain
	var clusters []cachetypes.Resource

	for _, route := range listenerIR.Routes {
		if route.Destination == nil {
			continue
		}
		clusterName := route.Destination.Name
		if !clusterSet[clusterName] {
			clusterSet[clusterName] = true
			clusters = append(clusters, buildL4Cluster(route.Destination, false))
		}

		tcpProxy := &tcpproxyv3.TcpProxy{
			StatPrefix:       route.Name,
			ClusterSpecifier: &tcpproxyv3.TcpProxy_Cluster{Cluster: clusterName},
			IdleTimeout:      durationpb.New(tcpIdleTimeout),
			AccessLog:        []*accesslogv3.AccessLog{buildTCPAccessLog()},
		}

		filterChains = append(filterChains, &listenerv3.FilterChain{
			Name: route.Name,
			Filters: []*listenerv3.Filter{{
				Name:       wellknown.TCPProxy,
				ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: mustAny(tcpProxy)},
			}},
		})
	}

	return &listenerv3.Listener{
		Name: listenerIR.Name,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address:       listenerIR.Address,
					PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: listenerIR.Port},
				},
			},
		},
		FilterChains: filterChains,
	}, clusters
}

// buildL4UDPListener creates an Envoy UDP listener from a ListenerIR with
// Protocol=UDP. Only the first route is used because a UDP listener has a
// single forwarding target (the udp_proxy filter does not support multiple
// clusters via filter chains the way TCP does). Returns nil when no valid
// route with a destination is present. The L4 STRICT_DNS cluster is built for
// the single destination.
func buildL4UDPListener(listenerIR *ir.ListenerIR, clusterSet map[string]bool) (*listenerv3.Listener, []cachetypes.Resource) {
	var clusters []cachetypes.Resource

	if len(listenerIR.Routes) == 0 || listenerIR.Routes[0].Destination == nil {
		return nil, nil
	}
	route := listenerIR.Routes[0]
	clusterName := route.Destination.Name

	if !clusterSet[clusterName] {
		clusterSet[clusterName] = true
		clusters = append(clusters, buildL4Cluster(route.Destination, false))
	}

	udpProxy := &udpproxyv3.UdpProxyConfig{
		StatPrefix:     route.Name,
		RouteSpecifier: &udpproxyv3.UdpProxyConfig_Cluster{Cluster: clusterName},
	}

	return &listenerv3.Listener{
		Name: listenerIR.Name,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address:       listenerIR.Address,
					Protocol:      corev3.SocketAddress_UDP,
					PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: listenerIR.Port},
				},
			},
		},
		ListenerFilters: []*listenerv3.ListenerFilter{{
			Name:       "envoy.filters.udp_listener.udp_proxy",
			ConfigType: &listenerv3.ListenerFilter_TypedConfig{TypedConfig: mustAny(udpProxy)},
		}},
		UdpListenerConfig: &listenerv3.UdpListenerConfig{},
	}, clusters
}

func buildL7Cluster(c *ir.ClusterIR) *clusterv3.Cluster {
	discoveryType := clusterv3.Cluster_STRICT_DNS
	if !c.UseDNS {
		discoveryType = clusterv3.Cluster_STATIC
	}
	cluster := &clusterv3.Cluster{
		Name:                 c.Name,
		ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: discoveryType},
		ConnectTimeout:       durationpb.New(connectTimeout),
		CommonHttpProtocolOptions: &corev3.HttpProtocolOptions{
			IdleTimeout: durationpb.New(clusterIdleTimeout),
		},
		LoadAssignment: &endpointv3.ClusterLoadAssignment{
			ClusterName: c.Name,
			Endpoints: []*endpointv3.LocalityLbEndpoints{{
				LbEndpoints: []*endpointv3.LbEndpoint{{
					HostIdentifier: &endpointv3.LbEndpoint_Endpoint{
						Endpoint: &endpointv3.Endpoint{
							Address: &corev3.Address{
								Address: &corev3.Address_SocketAddress{
									SocketAddress: &corev3.SocketAddress{
										Address:       c.Host,
										PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: c.Port},
									},
								},
							},
						},
					},
				}},
			}},
		},
	}
	if c.UpstreamMTLS != nil {
		cluster.TransportSocket = buildUpstreamMTLSTransport(c.UpstreamMTLS)
	}
	return cluster
}

func buildUpstreamMTLSTransport(m *ir.UpstreamMTLSIR) *corev3.TransportSocket {
	ads := &corev3.ConfigSource{
		ConfigSourceSpecifier: &corev3.ConfigSource_Ads{Ads: &corev3.AggregatedConfigSource{}},
		ResourceApiVersion:    corev3.ApiVersion_V3,
	}
	tlsContext := &tlsv3.UpstreamTlsContext{
		Sni: m.SNI,
		CommonTlsContext: &tlsv3.CommonTlsContext{
			TlsCertificateSdsSecretConfigs: []*tlsv3.SdsSecretConfig{{
				Name:      m.ClientCertSDS,
				SdsConfig: ads,
			}},
			ValidationContextType: &tlsv3.CommonTlsContext_CombinedValidationContext{
				CombinedValidationContext: &tlsv3.CommonTlsContext_CombinedCertificateValidationContext{
					DefaultValidationContext: &tlsv3.CertificateValidationContext{
						MatchTypedSubjectAltNames: []*tlsv3.SubjectAltNameMatcher{{
							SanType: tlsv3.SubjectAltNameMatcher_DNS,
							Matcher: &matcherv3.StringMatcher{
								MatchPattern: &matcherv3.StringMatcher_Exact{Exact: m.SNI},
							},
						}},
					},
					ValidationContextSdsSecretConfig: &tlsv3.SdsSecretConfig{
						Name:      m.TrustedCACerts,
						SdsConfig: ads,
					},
				},
			},
			AlpnProtocols: []string{"http/1.1"},
		},
	}
	return &corev3.TransportSocket{
		Name:       "envoy.transport_sockets.tls",
		ConfigType: &corev3.TransportSocket_TypedConfig{TypedConfig: mustAny(tlsContext)},
	}
}

func buildL4Cluster(dest *ir.DestinationIR, proxyProtocolUpstream bool) *clusterv3.Cluster {
	cluster := &clusterv3.Cluster{
		Name:                 dest.Name,
		ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STRICT_DNS},
		ConnectTimeout:       durationpb.New(connectTimeout),
		LoadAssignment: &endpointv3.ClusterLoadAssignment{
			ClusterName: dest.Name,
			Endpoints: []*endpointv3.LocalityLbEndpoints{{
				LbEndpoints: []*endpointv3.LbEndpoint{{
					HostIdentifier: &endpointv3.LbEndpoint_Endpoint{
						Endpoint: &endpointv3.Endpoint{
							Address: &corev3.Address{
								Address: &corev3.Address_SocketAddress{
									SocketAddress: &corev3.SocketAddress{
										Address:       dest.Host,
										PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: dest.Port},
									},
								},
							},
						},
					},
				}},
			}},
		},
	}

	if proxyProtocolUpstream {
		rawBufAny := mustAny(&rawtransportv3.RawBuffer{})
		ppUpstream := &ppupstreamv3.ProxyProtocolUpstreamTransport{
			Config: &corev3.ProxyProtocolConfig{Version: corev3.ProxyProtocolConfig_V1},
			TransportSocket: &corev3.TransportSocket{
				Name:       "envoy.transport_sockets.raw_buffer",
				ConfigType: &corev3.TransportSocket_TypedConfig{TypedConfig: rawBufAny},
			},
		}
		cluster.TransportSocket = &corev3.TransportSocket{
			Name:       "envoy.transport_sockets.upstream_proxy_protocol",
			ConfigType: &corev3.TransportSocket_TypedConfig{TypedConfig: mustAny(ppUpstream)},
		}
	}

	return cluster
}

func buildHTTPAccessLog() *accesslogv3.AccessLog {
	fileLog := &accesslogfilev3.FileAccessLog{
		Path: "/dev/stdout",
		AccessLogFormat: &accesslogfilev3.FileAccessLog_LogFormat{
			LogFormat: &corev3.SubstitutionFormatString{
				Format: &corev3.SubstitutionFormatString_TextFormatSource{
					TextFormatSource: &corev3.DataSource{
						Specifier: &corev3.DataSource_InlineString{
							InlineString: "[%START_TIME%] %DOWNSTREAM_REMOTE_ADDRESS% -> %UPSTREAM_HOST% %REQ(:AUTHORITY)% %REQ(:PATH)% %RESPONSE_CODE% duration=%DURATION%ms rx=%BYTES_RECEIVED% tx=%BYTES_SENT% flags=%RESPONSE_FLAGS% route=%ROUTE_NAME% cluster=%UPSTREAM_CLUSTER% details=%RESPONSE_CODE_DETAILS% ufail=%UPSTREAM_TRANSPORT_FAILURE_REASON% upstream_connection_id=%UPSTREAM_CONNECTION_ID% connection_termination_details=%CONNECTION_TERMINATION_DETAILS%\n",
						},
					},
				},
			},
		},
	}
	return &accesslogv3.AccessLog{
		Name:       "envoy.access_loggers.file",
		ConfigType: &accesslogv3.AccessLog_TypedConfig{TypedConfig: mustAny(fileLog)},
	}
}

func buildTCPAccessLog() *accesslogv3.AccessLog {
	fileLog := &accesslogfilev3.FileAccessLog{
		Path: "/dev/stdout",
		AccessLogFormat: &accesslogfilev3.FileAccessLog_LogFormat{
			LogFormat: &corev3.SubstitutionFormatString{
				Format: &corev3.SubstitutionFormatString_TextFormatSource{
					TextFormatSource: &corev3.DataSource{
						Specifier: &corev3.DataSource_InlineString{
							InlineString: "[%START_TIME%] %DOWNSTREAM_REMOTE_ADDRESS% -> %UPSTREAM_HOST% SNI=%REQUESTED_SERVER_NAME% duration=%DURATION%ms rx=%BYTES_RECEIVED% tx=%BYTES_SENT% flags=%RESPONSE_FLAGS%\n",
						},
					},
				},
			},
		},
	}
	return &accesslogv3.AccessLog{
		Name:       "envoy.access_loggers.file",
		ConfigType: &accesslogv3.AccessLog_TypedConfig{TypedConfig: mustAny(fileLog)},
	}
}

func parseCIDR(cidr string) (*corev3.CidrRange, error) {
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		ip := net.ParseIP(cidr)
		if ip == nil {
			return nil, fmt.Errorf("invalid CIDR %q", cidr)
		}
		return &corev3.CidrRange{
			AddressPrefix: ip.String(),
			PrefixLen:     wrapperspb.UInt32(32),
		}, nil
	}
	ones, _ := ipNet.Mask.Size()
	return &corev3.CidrRange{
		AddressPrefix: ipNet.IP.String(),
		PrefixLen:     wrapperspb.UInt32(uint32(ones)),
	}, nil
}

// Suppress unused import warnings
var _ = matcherv3.StringMatcher{}
var _ = structpb.Value{}
var _ = tlsv3.DownstreamTlsContext{}
