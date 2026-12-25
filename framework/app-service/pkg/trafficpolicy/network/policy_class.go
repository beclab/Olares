package network

import (
	"fmt"

	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
)

const (
	ClassLabel      = "access.olares.io/network-class"
	HTTPCompatLabel = "access.olares.io/http-compat"

	baseline   = "baseline"
	nonMesh    = "non-mesh"
	httpCompat = "http-compat"
)

// Class describes why the policy exists. A mixed policy also grants traffic
// outside the known HTTP path. Never withdraw it as a unit on mesh adoption.
type policyProfile struct {
	class, compat string
}

// This is also the required template inventory. A lost template must fail the
// load before reconciliation can prune anything. Keep native selectors intact.
var required = map[string]policyProfile{
	// Isolation, mesh transport and gateway bootstrap.
	"os-mesh/mesh-control":        {baseline, "none"},
	"integration-mesh-inbound":    {baseline, "none"},
	"infisical-mesh-inbound":      {baseline, "none"},
	"mesh-inbound":                {baseline, "none"},
	"others-np":                   {baseline, "none"},
	SameNamespace:                 {baseline, "mixed"},
	GatewayIngress:                {baseline, "none"},
	UpstreamIngress:               {baseline, "none"},
	ProxyIngress:                  {baseline, "none"},
	"os-framework/" + KeysIngress: {baseline, "mixed"},

	// Direct metrics clients use the receiver's Pod port.
	"kubesphere-system/olares-bfl-ks-api":                {httpCompat, "direct"},
	"kubesphere-monitoring-system/olares-bfl-prometheus": {httpCompat, "direct"},

	// Namespace isolation and legacy grants share a selector. These include
	// the dynamic owner, dependency and tunnel bindings in bind().
	"underlayer-system-np": {baseline, "mixed"},
	"os-system-np":         {baseline, "mixed"},
	"os-network-np":        {baseline, "mixed"},
	"os-protected-np":      {baseline, "mixed"},
	"user-system-np":       {baseline, "mixed"},
	"user-space-np":        {baseline, "mixed"},
	"app-np":               {baseline, "mixed"},
	"shared-np":            {baseline, "mixed"},
	"shared-entrance-np":   {baseline, "mixed"},

	// Preserve native database and message protocols. The existing grants
	// are not port-limited, so they can also carry HTTP.
	"middleware-np":        {nonMesh, "mixed"},
	"system-middleware-np": {nonMesh, "mixed"},

	// Direct tenant dependencies use backend ports (Redis 6379 targets KVrocks 6666).
	"desktop-citus":     {nonMesh, "none"},
	"desktop-nats":      {nonMesh, "none"},
	"desktop-kvrocks":   {nonMesh, "none"},
	"jfsnotify-kvrocks": {nonMesh, "none"},
	"files-np":          {nonMesh, "none"},
	// Direct application access. Review unbounded ports and OTLP/gRPC
	// independently before withdrawing the corresponding HTTP grants.
	"system-provider-np":         {httpCompat, "mixed"},
	"opentelemetry-collector-np": {httpCompat, "mixed"},
}

// Classification only describes a grant. It never grants admission.
// Existing workload labels provide migration hints for 1.12.9. New components
// may specify a class; an unknown protocol always needs mixed-flow review.
func componentProfile(p *net.NetworkPolicy) policyProfile {
	switch p.Labels[ClassLabel] {
	case baseline, nonMesh, httpCompat:
		return policyProfile{p.Labels[ClassLabel], "mixed"}
	}
	match := p.Spec.PodSelector.MatchLabels
	switch {
	case match["app"] == "citus" || match["app.kubernetes.io/name"] == "nats":
		return policyProfile{nonMesh, "none"}
	case match["app"] == "headscale" || match["app"] == "lldap" || match["app"] == "zot":
		return policyProfile{httpCompat, "direct"}
	default:
		return policyProfile{nonMesh, "mixed"}
	}
}

// Classification is release metadata only. It never selects a grant, proves
// ownership or authorizes pruning. The normal readback repairs label drift.
func (c *Catalog) stamp(p *net.NetworkPolicy, ns *core.Namespace) error {
	profile, ok := c.profiles[p.Name]
	if p.Name == wizardPolicy || (p.Namespace == "os-gateway" && p.Name == "entry-l4") || (p.Namespace == "os-mesh" && p.Name == "mesh-webhooks") {
		profile, ok = policyProfile{baseline, "none"}, true
	}
	if isDirect(p) {
		profile, ok = policyProfile{nonMesh, "none"}, true
	}
	if !ok {
		profile, ok = c.profiles[p.Namespace+"/"+p.Name]
	}
	if !ok {
		return fmt.Errorf("missing policy class for %s/%s", p.Namespace, p.Name)
	}
	p.Labels = map[string]string{
		ManagedBy: Executor, ScopeLabel: string(ns.UID),
		ClassLabel: profile.class, HTTPCompatLabel: profile.compat,
	}
	if p.Annotations == nil {
		p.Annotations = map[string]string{}
	}
	p.Annotations[TemplateKey] = c.Digest
	return nil
}
