package routecontrol

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const entryNamespaceLabel = "gateway.olares.io/entry-enabled"

func entryRouteScope(l map[string]any) bool {
	kinds, _, _ := unstructured.NestedSlice(l, "allowedRoutes", "kinds")
	ns, _, _ := unstructured.NestedMap(l, "allowedRoutes", "namespaces")
	labels, _, _ := unstructured.NestedStringMap(ns, "selector", "matchLabels")
	if len(kinds) != 1 || ns["from"] != "Selector" || labels[entryNamespaceLabel] != "true" {
		return false
	}
	k, _ := kinds[0].(map[string]any)
	return k["kind"] == "HTTPRoute" && k["group"] == gatewayGVK.Group
}

func entryGatewayReady(ctx context.Context, c client.Reader, protected bool) error {
	gw := &unstructured.Unstructured{}
	gw.SetGroupVersionKind(gatewayGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: defaultGatewayNS, Name: defaultGatewayName}, gw); err != nil {
		return err
	}
	conditions, _, _ := unstructured.NestedSlice(gw.Object, "status", "conditions")
	if gw.GetDeletionTimestamp() != nil || !entryConditions(conditions, gw.GetGeneration(), "Programmed") {
		return fmt.Errorf("gateway is not programmed")
	}
	listeners, _, _ := unstructured.NestedSlice(gw.Object, "status", "listeners")
	spec, _, _ := unstructured.NestedSlice(gw.Object, "spec", "listeners")
	for _, channel := range []struct {
		name, policy string
		port         int64
	}{
		{businessSection, "app-gateway-l4-entry-mtls", 8443}, {authSection, "app-gateway-l4-authz-mtls", 9444},
	} {
		if !protected && channel.name == authSection {
			continue
		}
		matches := func(raw any) bool {
			l, _ := raw.(map[string]any)
			if l["name"] != channel.name || l["protocol"] != "HTTPS" || l["port"] != channel.port || !entryRouteScope(l) {
				return false
			}
			tls, _, _ := unstructured.NestedMap(l, "tls")
			refs, _, _ := unstructured.NestedSlice(tls, "certificateRefs")
			return tls["mode"] == "Terminate" && entrySecret(refs)
		}
		ready := func(raw any) bool {
			l, _ := raw.(map[string]any)
			cs, _, _ := unstructured.NestedSlice(l, "conditions")
			return l["name"] == channel.name && entryConditions(cs, gw.GetGeneration(), "Programmed") && entryConditions(cs, gw.GetGeneration(), "ResolvedRefs")
		}
		if !slices.ContainsFunc(spec, matches) || !slices.ContainsFunc(listeners, ready) {
			return fmt.Errorf("unavailable Entry listener %s", channel.name)
		}
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(securityPolicyGVK.GroupVersion().WithKind("ClientTrafficPolicy"))
		if err := c.Get(ctx, client.ObjectKey{Namespace: defaultGatewayNS, Name: channel.policy}, o); err != nil {
			return err
		}
		if !entryAccepted(o, channel.name) || !validEntryClient(o, channel.name) {
			return fmt.Errorf("unverified client policy for %s", channel.name)
		}
	}
	return nil
}

func entrySecret(refs []any) bool {
	if len(refs) != 1 {
		return false
	}
	ref, _ := refs[0].(map[string]any)
	return ref["name"] == "olares-l4-agw-mtls" && (ref["kind"] == nil || ref["kind"] == "Secret") &&
		(ref["group"] == nil || ref["group"] == "") && (ref["namespace"] == nil || ref["namespace"] == defaultGatewayNS)
}

func validEntryClient(p *unstructured.Unstructured, section string) bool {
	ref, _, _ := unstructured.NestedMap(p.Object, "spec", "targetRef")
	if ref["name"] != defaultGatewayName || ref["kind"] != "Gateway" || ref["group"] != gatewayGVK.Group || ref["sectionName"] != section {
		return false
	}
	tls, _, _ := unstructured.NestedMap(p.Object, "spec", "tls")
	protocols, _, _ := unstructured.NestedStringSlice(tls, "alpnProtocols")
	v, _, _ := unstructured.NestedMap(tls, "clientValidation")
	cas, _, _ := unstructured.NestedSlice(v, "caCertificateRefs")
	sans, _, _ := unstructured.NestedMap(v, "subjectAltNames")
	dns, _, _ := unstructured.NestedSlice(sans, "dnsNames")
	if len(protocols) != 1 || protocols[0] != "http/1.1" || v["mode"] != "RequireAndVerify" || !entrySecret(cas) || len(sans) != 1 || len(dns) != 1 {
		return false
	}
	name, _ := dns[0].(map[string]any)
	if name["type"] != "Exact" || name["value"] != "l4-bfl-proxy.entry.client" {
		return false
	}
	headers, _, _ := unstructured.NestedMap(p.Object, "spec", "headers", "earlyRequestHeaders")
	remove, _, _ := unstructured.NestedStringSlice(headers, "remove")
	patterns, _, _ := unstructured.NestedSlice(headers, "removeOnMatch")
	if len(headers) != 2 || len(patterns) != 2 {
		return false
	}
	for _, key := range []string{"x-bfl-user", "x-caller-appid", "x-caller-user", "x-olares-caller-jwt", "x-olares-user-assertion", "x-olares-client-auth", "l5d-client-id", "l5d-dst-override", "x-envoy-auth-headers-to-remove", "x-olares-tenant", "x-olares-auth-tenant"} {
		if !slices.ContainsFunc(remove, func(s string) bool { return strings.EqualFold(s, key) }) {
			return false
		}
	}
	for _, key := range []string{"remote-", "authelia-"} {
		if !slices.ContainsFunc(patterns, func(raw any) bool { m, _ := raw.(map[string]any); return m["type"] == "Prefix" && m["value"] == key }) {
			return false
		}
	}
	return true
}
