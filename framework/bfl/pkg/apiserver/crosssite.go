package apiserver

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"bytetrade.io/web3os/bfl/pkg/api/response"

	"github.com/emicklei/go-restful/v3"
)

const bflGateway = "app-gateway-proxy.os-gateway.serviceaccount.identity.os-mesh.cluster.local"

// crossSite refuses a browser write that did not come from this entrance.
func crossSite(req *restful.Request, resp *restful.Response, chain *restful.FilterChain) {
	if refusedCrossSite(req.Request) {
		response.HandleForbidden(resp, response.NewTokenValidationError("cross-site request refused"))
		return
	}
	chain.ProcessFilter(req, resp)
}

func refusedCrossSite(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	peers := r.Header.Values("L5d-Client-Id")
	if len(peers) == 1 && peers[0] != "" && peers[0] != bflGateway {
		return false
	}
	marker := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Olares-Client-Auth")))
	if marker == "header" || marker == "" && r.Header.Get("X-Authorization") != "" {
		return false
	}
	switch strings.ToLower(r.Header.Get("Sec-Fetch-Site")) {
	case "same-site", "cross-site":
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if origin == "null" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return true
	}
	entrance := r.Header.Get("X-Forwarded-Host")
	if entrance == "" {
		entrance = r.Host
	}
	return !strings.EqualFold(bflHostOnly(parsed.Host), bflHostOnly(entrance))
}

func bflHostOnly(host string) string {
	host = strings.TrimSpace(host)
	if name, port, err := net.SplitHostPort(host); err == nil && (port == "443" || port == "80") {
		return name
	}
	return host
}
