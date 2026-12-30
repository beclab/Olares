package routecontrol

import (
	"fmt"
	"slices"
	"strings"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

var backendTrafficPolicyGVK = schema.GroupVersionKind{
	Group:   "gateway.envoyproxy.io",
	Version: "v1alpha1",
	Kind:    "BackendTrafficPolicy",
}

const (
	entryLabel      = "gateway.olares.io/entry-registry"
	businessSection = "l4-mtls"
	authSection     = "l4-authz"
	authBackend     = "authelia-backend"
	authNamespace   = "os-framework"
	verifyPath      = "/api/verify"
)

type systemTarget struct {
	host, service string
	port          int32
	required      bool
}

var systems = map[string]systemTarget{
	"sys-auth":           {"auth.", "authelia-svc", 80, true},
	"sys-desktop":        {"desktop.", "edge-desktop", 80, true},
	"sys-wizard":         {"wizard.", "wizard", 80, false},
	"sys-profile":        {"", "profile-service", 3000, false},
	"sys-dashboard":      {"dashboard.", "dashboard-service", 80, false},
	"sys-control-hub":    {"control-hub.", "control-hub-service", 80, false},
	"sys-profile-editor": {"profile.", "profile-service", 80, false},
	"sys-headscale":      {"headscale.", "headscale-svc", 80, true},
	"sys-settings":       {"settings.", "settings-service", 80, true},
	"sys-files":          {"files.", "files-fe-service", 80, true},
	"sys-vault":          {"vault.", "vault-service", 80, true},
	"sys-market":         {"market.", "appstore-fe-service", 80, true},
	"sys-share":          {"share.", "share-fe-service", 80, false},
}

// EntryBinding is an attestation of the enrolled route, receiver
// and its mesh dependencies. The SRR spec (pinned by UID and generation)
// remains the single source of host and backend configuration.
type backendIdentity struct {
	Application, Manager, Controller, Account types.UID
	Listener                                  struct{ Port int32 }
}
type EntryBinding struct {
	AuthLevel                                   string
	AccountName                                 string
	Registry                                    string
	Backend                                     backendIdentity
	Owner, Zone                                 string
	AssertionFrontendUID                        types.UID
	OwnerUID, CreatorUID                        types.UID
	NamespaceUID, ServiceUID, AuthUID, GrantUID types.UID
	Generation                                  int64
}

type entryPlan struct {
	extra                           []entryPlan
	business, auth, policy, upgrade *unstructured.Unstructured
}

func entryBackend(ns, name string, port int32) map[string]any {
	return map[string]any{"group": "", "kind": "Service", "namespace": ns, "name": name, "port": int64(port), "weight": int64(1)}
}

// L4 owns the request deadline. The l4-mtls ClientTrafficPolicy bounds idle streams.
func businessTimeouts() map[string]any {
	return map[string]any{"request": "0s", "backendRequest": "0s"}
}

func (b EntryBinding) compile(r *srr.SharedRouteRegistry) (entryPlan, error) {
	ref := r.Spec.Upstream
	if b.OwnerUID == "" || r.UID == "" || r.Generation <= 0 || b.Generation != r.Generation || r.DeletionTimestamp != nil || b.NamespaceUID == "" || b.ServiceUID == "" ||
		r.Spec.EntranceClass != srr.EntranceClassApplication || r.Spec.RouteMode != srr.RouteModeGateway ||
		len(validation.IsDNS1123Label(b.Owner)) != 0 || len(validation.IsDNS1123Subdomain(b.Zone)) != 0 ||
		r.Annotations["gateway.olares.io/extauth-user"] != b.Owner || len(r.Spec.HostPatterns) == 0 ||
		(ref.ServiceNamespace != "" && ref.ServiceNamespace != r.Namespace) || len(validation.IsDNS1035Label(ref.ServiceName)) != 0 ||
		ref.Port < 1 || ref.Port > 65535 || ref.PortName != "" {
		return entryPlan{}, fmt.Errorf("unbound Entry registry")
	}
	system, fixed := systems[r.Name]
	if b.CreatorUID != "" {
		if r.Name != "sys-wizard" {
			return entryPlan{}, fmt.Errorf("guest is limited to activation")
		}
		system.host = "wizard-" + b.Owner + "."
	}
	if !fixed || (r.Namespace != "user-space-"+b.Owner || r.Labels["gateway.olares.io/system-plane"] != "true" ||
		r.Labels[ManagedByLabel] != ManagedByValue || ref.ServiceName != system.service || ref.Port != system.port) {
		return entryPlan{}, fmt.Errorf("system receiver differs from release")
	}
	hosts := slices.Clone(r.Spec.HostPatterns)
	slices.Sort(hosts)
	local, _, _ := strings.Cut(b.Zone, ".")
	for idx, host := range hosts {
		if len(validation.IsDNS1123Subdomain(host)) != 0 || idx > 0 && hosts[idx-1] == host ||
			host != system.host+b.Zone && host != system.host+local+".olares.local" {
			return entryPlan{}, fmt.Errorf("invalid Entry authority")
		}
	}
	if !slices.Contains(hosts, system.host+b.Zone) || !slices.Contains(hosts, system.host+local+".olares.local") {
		return entryPlan{}, fmt.Errorf("missing primary authority")
	}
	public := r.Name == "sys-auth" || r.Name == "sys-wizard"
	if !public && (b.AuthUID == "" || b.GrantUID == "") {
		return entryPlan{}, fmt.Errorf("missing verification receiver")
	}
	route := func(name, section, path string, target map[string]any, filters ...any) *unstructured.Unstructured {
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(gatewayGVK.GroupVersion().WithKind("HTTPRoute"))
		o.SetName(name)
		o.SetNamespace(r.Namespace)
		setOwnerSRR(o, r)
		o.SetLabels(map[string]string{entryLabel: string(r.UID)})
		rule := map[string]any{"matches": []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": path}}}, "backendRefs": []any{target}}
		if section == businessSection {
			rule["timeouts"] = businessTimeouts()
		} else {
			rule["timeouts"] = map[string]any{"request": "15s", "backendRequest": "15s"}
		}
		if len(filters) > 0 {
			rule["filters"] = filters
		}
		parent := map[string]any{
			"group": gatewayGVK.Group, "kind": "Gateway", "name": defaultGatewayName,
			"namespace": defaultGatewayNS, "sectionName": section,
		}
		o.Object["spec"] = map[string]any{"parentRefs": []any{parent}, "rules": []any{rule}}
		_ = unstructured.SetNestedStringSlice(o.Object, hosts, "spec", "hostnames")
		return o
	}
	target := entryBackend(r.Namespace, ref.ServiceName, ref.Port)
	if r.Name == "sys-wizard" {
		// Activation runs before a session exists, so BFL takes the tenant here.
		return entryPlan{business: route(r.Name, businessSection, "/", target, map[string]any{
			"type":                  "RequestHeaderModifier",
			"requestHeaderModifier": map[string]any{"set": []any{map[string]any{"name": "X-BFL-USER", "value": b.Owner}}},
		})}, nil
	}
	if public {
		// Auth derives the tenant from the login frontend's workload identity.
		return entryPlan{business: route(r.Name, businessSection, "/", target)}, nil
	}
	verifier := entryBackend(authNamespace, authBackend, 9091)
	rewrite := map[string]any{
		"type":       "URLRewrite",
		"urlRewrite": map[string]any{"path": map[string]any{"type": "ReplaceFullPath", "replaceFullPath": verifyPath + "/tenants/" + b.Owner}},
	}
	check := route(r.Name+"-l4-authz", authSection, verifyPath, verifier, rewrite)
	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(securityPolicyGVK)
	policy.SetName(r.Name + "-entry-auth")
	policy.SetNamespace(r.Namespace)
	setOwnerSRR(policy, r)
	policy.SetLabels(map[string]string{entryLabel: string(r.UID)})
	policy.Object["spec"] = map[string]any{
		"targetRef": map[string]any{"group": gatewayGVK.Group, "kind": "HTTPRoute", "name": r.Name},
		"extAuth": map[string]any{
			"failOpen":         false,
			"headersToExtAuth": []any{"authorization", "cookie", "x-forwarded-for", "x-authorization", "accept", "x-original-url", "x-original-method"},
			"http": map[string]any{
				"pathOverride":     receiverVerifyPath(b.Owner, r),
				"backendRefs":      []any{entryBackend(authNamespace, authBackend, 9091)},
				"headersToBackend": verifiedHeaders(r.Name, b.AssertionFrontendUID != ""),
			},
		},
	}
	business := route(r.Name, businessSection, "/", target)
	plan := entryPlan{business: business, auth: check, policy: policy}
	if r.Name == "sys-headscale" {
		plan.upgrade = desiredHeadscaleUpgrade(r)
	}
	return plan, nil
}

func desiredHeadscaleUpgrade(r *srr.SharedRouteRegistry) *unstructured.Unstructured {
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(backendTrafficPolicyGVK)
	o.SetName(r.Name + "-upgrade")
	o.SetNamespace(r.Namespace)
	setOwnerSRR(o, r)
	o.SetLabels(map[string]string{entryLabel: string(r.UID)})
	o.Object["spec"] = map[string]any{
		"targetRef": map[string]any{
			"group": gatewayGVK.Group,
			"kind":  "HTTPRoute",
			"name":  r.Name,
		},
		"httpUpgrade": []any{
			map[string]any{"type": "websocket"},
			map[string]any{"type": "tailscale-control-protocol"},
		},
	}
	return o
}

// receiverVerifyPath names the backend of an entrance, so Auth can keep
// platform credentials from it.
func receiverVerifyPath(owner string, r *srr.SharedRouteRegistry) string {
	return verifyPath + "/v2/tenants/" + owner + "/receivers/" + r.Namespace + "/" + r.Name
}

// Only the enrolled platform frontend can forward a proof to Files or Market.
// Auth independently selects its audience by the original method and URL.
func verifiedHeaders(name string, enrolled bool) []any {
	headers := []any{"x-bfl-user", "remote-user", "remote-groups", "cookie", "x-olares-client-auth"}
	// Market and Desktop WebSockets need the verified SID when the browser
	// cannot read the HttpOnly login cookie. Settings also uses it for HTTP.
	if enrolled && (name == "sys-desktop" || name == "sys-settings" || name == "sys-market") {
		headers = append(headers, "remote-session-id")
	}
	switch name {
	case "sys-desktop", "sys-files", "sys-market", "sys-settings":
		if enrolled {
			headers = append(headers, "x-olares-user-assertion")
		}
	}
	return headers
}
