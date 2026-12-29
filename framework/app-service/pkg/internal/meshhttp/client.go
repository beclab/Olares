// Package meshhttp creates clients for fixed, internal workload destinations.
package meshhttp

import (
	"net/http"
	"time"

	"github.com/go-resty/resty/v2"
)

// Do not use environment proxies or follow redirects with tenant metadata.
// Share connections, but keep request headers and timeouts private to each client.
var transport = &http.Transport{MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second}

func New(account, namespace string) *resty.Client {
	return resty.NewWithClient(&http.Client{Transport: transport, Timeout: 5 * time.Second}).
		SetRedirectPolicy(resty.NoRedirectPolicy()).
		SetHeader("l5d-require-id", account+"."+namespace+".serviceaccount.identity.os-mesh.cluster.local")
}
