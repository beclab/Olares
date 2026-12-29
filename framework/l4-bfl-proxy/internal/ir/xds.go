package ir

import (
	"reflect"
	"time"
)

type ProtocolType string

const (
	ProtocolHTTP ProtocolType = "HTTP"
	ProtocolTLS  ProtocolType = "TLS"
	ProtocolTCP  ProtocolType = "TCP"
	ProtocolUDP  ProtocolType = "UDP"
)

type HTTPListenerIR struct {
	Name            string
	Address         string
	Port            uint32
	TLS             bool
	ProxyProtocol   bool
	IsRedirect      bool
	VirtualHosts    []*VirtualHostIR
	DefaultResponse *DirectResponseIR
	PingRoute       bool

	SNIMatches  []string  // SNI patterns for filter chain matching (multi-user)
	SourceCIDRs []string  // source CIDR restrictions (deny_all)
	TLSCert     *SecretIR // per-user TLS certificate
	UserName    string    // user identifier for per-user ext_authz
	// CreatedAt is the creation time of the underlying config (custom domain
	// cert). When two chains match the same SNI, the earliest-created wins and
	// later duplicates are dropped. Zero for chains without a dated source.
	CreatedAt time.Time
}

type VirtualHostIR struct {
	Name                  string
	Domains               []string
	Routes                []*HTTPRouteIR
	EnableOIDC            bool
	EnableWindowPushState bool
	Language              string
	UserZone              string
	UserName              string
	SourceCIDRs           []string // When non-empty, only these source IPs may reach this VH (RBAC).
	// IsFileserver is true for vhosts that host fileserver routes (files/settings apps).
	// Used by the xds layer to attach CORS response headers
	// that the upstream fileserver / nginx do not emit, so Capacitor / browser
	// cross-origin requests to /api/preview/*, /api/raw/*, etc. succeed.
	IsFileserver bool
	// Retired device links belong to Settings and Desktop only.
	StripDeviceSSO bool
	// IsCustomDomain is true for app third-party custom-domain vhosts.
	// Those vhosts omit the platform X-Robots-Tag so the app can control indexing.
	IsCustomDomain bool
	// Priority controls who keeps a domain when two virtual hosts in the same
	// route config declare it. Domains are claimed in descending Priority order
	// (higher wins); within the same priority the earlier-declared vhost wins.
	// System services (auth/desktop/wizard) use a high priority so a
	// misconfigured app can never hijack their domains. Default 0.
	Priority int
}

type HTTPRouteIR struct {
	Name                  string
	PathPrefix            string
	PathExact             string
	PathRegex             string
	Cluster               string
	RequestHeaders        map[string]string
	HeaderMatches         []HeaderMatchIR
	DirectResponse        *DirectResponseIR
	ExtAuth               *ExtAuthConfigIR
	WebSocketUpgrade      bool
	BypassSourceCIDR      bool
	DisableRequestTimeout bool
	RegistryRealm         string
	RedirectScheme        string
}

// HeaderMatchIR is an AND-ed request header condition on a route match.
type HeaderMatchIR struct {
	Name      string
	Exact     string
	SafeRegex string
}

type DirectResponseIR struct {
	Status      uint32
	Body        string
	ContentType string
}

type ExtAuthConfigIR struct {
	PolicyHost     string // Optional host whose existing Authelia policy authorizes the route.
	Cluster        string
	PathPrefix     string
	RequestHeaders []string
	Disabled       bool
}

type StreamListenerIR struct {
	Name     string
	Address  string
	Port     uint32
	Protocol string // "tcp" or "udp"
	Cluster  string
}

type ClusterIR struct {
	Name   string
	Host   string
	Port   uint32
	UseDNS bool
	// UpstreamMTLS enables client TLS to app-gateway when the feature flag is on.
	// SDS secret names reference rotated entry CA material separate from Linkerd CA.
	UpstreamMTLS *UpstreamMTLSIR
}

// UpstreamMTLSIR describes L4→app-gateway client mTLS (default off).
type UpstreamMTLSIR struct {
	SNI            string
	ClientCertSDS  string
	TrustedCACerts string // SDS CA secret name
}

type SecretIR struct {
	Name     string
	CertData string
	KeyData  string
	// TrustedCA, when set, emits an SDS ValidationContext (CA only) instead of a TLS certificate.
	TrustedCA string
}

type Xds struct {
	Listeners       []*ListenerIR
	HTTPListeners   []*HTTPListenerIR
	StreamListeners []*StreamListenerIR
	Clusters        []*ClusterIR
	Secrets         []*SecretIR
}

type ListenerIR struct {
	Name          string
	Address       string
	Port          uint32
	Protocol      ProtocolType
	ProxyProtocol bool
	TLSInspector  bool
	Routes        []*RouteIR
	HTTPRedirect  *HTTPRedirectIR
}

type HTTPRedirectIR struct {
	Scheme string
	Code   int
}

type RouteIR struct {
	Name                  string
	SNIMatches            []string
	SourcePrefixRanges    []string
	Destination           *DestinationIR
	ProxyProtocolUpstream bool
}

type DestinationIR struct {
	Name string
	Host string
	Port uint32
}

func (x *Xds) Equal(other *Xds) bool {
	if x == nil && other == nil {
		return true
	}
	if x == nil || other == nil {
		return false
	}
	return reflect.DeepEqual(x, other)
}

func (x *Xds) DeepCopy() *Xds {
	if x == nil {
		return nil
	}
	out := &Xds{}
	for _, l := range x.Listeners {
		out.Listeners = append(out.Listeners, l.DeepCopy())
	}
	for _, l := range x.HTTPListeners {
		out.HTTPListeners = append(out.HTTPListeners, l.DeepCopy())
	}
	for _, l := range x.StreamListeners {
		cp := *l
		out.StreamListeners = append(out.StreamListeners, &cp)
	}
	for _, c := range x.Clusters {
		cp := *c
		out.Clusters = append(out.Clusters, &cp)
	}
	for _, s := range x.Secrets {
		cp := *s
		out.Secrets = append(out.Secrets, &cp)
	}
	return out
}

func (l *ListenerIR) DeepCopy() *ListenerIR {
	if l == nil {
		return nil
	}
	out := *l
	out.Routes = nil
	for _, r := range l.Routes {
		out.Routes = append(out.Routes, r.DeepCopy())
	}
	if l.HTTPRedirect != nil {
		redir := *l.HTTPRedirect
		out.HTTPRedirect = &redir
	}
	return &out
}

func (l *HTTPListenerIR) DeepCopy() *HTTPListenerIR {
	if l == nil {
		return nil
	}
	out := *l
	out.VirtualHosts = nil
	for _, vh := range l.VirtualHosts {
		out.VirtualHosts = append(out.VirtualHosts, vh.DeepCopy())
	}
	if l.DefaultResponse != nil {
		cp := *l.DefaultResponse
		out.DefaultResponse = &cp
	}
	out.SNIMatches = append([]string(nil), l.SNIMatches...)
	out.SourceCIDRs = append([]string(nil), l.SourceCIDRs...)
	if l.TLSCert != nil {
		cp := *l.TLSCert
		out.TLSCert = &cp
	}
	return &out
}

func (vh *VirtualHostIR) DeepCopy() *VirtualHostIR {
	if vh == nil {
		return nil
	}
	out := *vh
	out.Domains = append([]string(nil), vh.Domains...)
	out.SourceCIDRs = append([]string(nil), vh.SourceCIDRs...)
	out.Routes = nil
	for _, r := range vh.Routes {
		out.Routes = append(out.Routes, r.DeepCopy())
	}
	return &out
}

func (r *HTTPRouteIR) DeepCopy() *HTTPRouteIR {
	if r == nil {
		return nil
	}
	out := *r
	if r.RequestHeaders != nil {
		out.RequestHeaders = make(map[string]string, len(r.RequestHeaders))
		for k, v := range r.RequestHeaders {
			out.RequestHeaders[k] = v
		}
	}
	if r.HeaderMatches != nil {
		out.HeaderMatches = append([]HeaderMatchIR(nil), r.HeaderMatches...)
	}
	if r.DirectResponse != nil {
		cp := *r.DirectResponse
		out.DirectResponse = &cp
	}
	if r.ExtAuth != nil {
		cp := *r.ExtAuth
		out.ExtAuth = &cp
	}
	return &out
}

func (r *RouteIR) DeepCopy() *RouteIR {
	if r == nil {
		return nil
	}
	out := *r
	out.SNIMatches = append([]string(nil), r.SNIMatches...)
	out.SourcePrefixRanges = append([]string(nil), r.SourcePrefixRanges...)
	if r.Destination != nil {
		dest := *r.Destination
		out.Destination = &dest
	}
	return &out
}
