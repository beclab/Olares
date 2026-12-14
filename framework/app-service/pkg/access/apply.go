package access

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	ManagedByLabel        = "app.kubernetes.io/managed-by"
	ManagedByAccessPolicy = "access-policy"
	policyRouteGroup      = "gateway.networking.k8s.io"
	PolicyNameLabel       = "access.olares.io/policy"
)

// DesiredObject is one projected API object the reconciler should apply or delete.
type DesiredObject struct {
	GVK       schema.GroupVersionKind
	Namespace string
	Name      string
	Object    *unstructured.Unstructured
	Delete    bool
}

type linkerdObjects struct {
	server, identity, route, authorization DesiredObject
}

func (o linkerdObjects) all() []DesiredObject {
	return []DesiredObject{o.server, o.identity, o.route, o.authorization}
}

func projection(gvk schema.GroupVersionKind, ns, name, owner string, spec map[string]any) DesiredObject {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	u.SetNamespace(ns)
	u.SetName(name)
	u.SetLabels(map[string]string{ManagedByLabel: ManagedByAccessPolicy, PolicyNameLabel: owner})
	if spec != nil {
		u.Object["spec"] = spec
	}
	return DesiredObject{GVK: gvk, Namespace: ns, Name: name, Object: u}
}

var (
	serverGVK        = schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"}
	identityGVK      = schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "MeshTLSAuthentication"}
	authorizationGVK = schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "AuthorizationPolicy"}
)

func (o DesiredObject) ref() map[string]any {
	return map[string]any{"group": o.GVK.Group, "kind": o.GVK.Kind, "name": o.Name}
}

// BuildLinkerdObjects returns default deny, caller identity, route and permission in apply order.
func BuildLinkerdObjects(plan CompiledObjects, p PolicySpec) ([]DesiredObject, error) {
	if plan.SkipCompile {
		if p.DesiredState == DesiredRevoked {
			return deleteMarkers(plan, p), nil
		}
		return nil, nil
	}
	o, err := renderLinkerd(plan, p)
	if err != nil {
		return nil, err
	}
	return o.all(), nil
}

func activeLinkerd(p PolicySpec) (linkerdObjects, error) {
	plan, err := CompilePolicy(p, true)
	if err != nil {
		return linkerdObjects{}, err
	}
	return renderLinkerd(plan, p)
}

func renderLinkerd(plan CompiledObjects, p PolicySpec) (linkerdObjects, error) {
	var o linkerdObjects
	if plan.SkipCompile || plan.ServerName == "" || plan.MeshTLSAuthName == "" || plan.AuthorizationPolicyName == "" || plan.HTTPRouteName == "" || plan.IdentityNamespace == "" || plan.IdentityServiceAccount == "" {
		return o, fmt.Errorf("incomplete compile plan")
	}
	if err := ValidateHTTPRules(p.Rules); err != nil {
		return o, err
	}
	owner := projectionOwner(p)
	serverOwner := owner
	if p.ServerID != "" {
		serverOwner = p.ServerID
	}
	selector := map[string]any{}
	for k, v := range p.TargetSelector {
		selector[k] = v
	}
	if len(selector) == 0 {
		selector["app"] = p.Name
	}
	o.server = projection(serverGVK, p.Namespace, plan.ServerName, serverOwner, map[string]any{
		"port": int64(p.ServerPort), "accessPolicy": "deny", "proxyProtocol": "unknown",
		"podSelector": map[string]any{"matchLabels": selector},
	})
	o.identity = projection(identityGVK, p.Namespace, plan.MeshTLSAuthName, owner, map[string]any{
		"identityRefs": []any{map[string]any{"kind": "ServiceAccount", "namespace": plan.IdentityNamespace, "name": plan.IdentityServiceAccount}},
	})
	routeOwner := owner
	if sharedDirect(p) {
		routeOwner = serverOwner
	}
	o.route = projection(routeGVK, p.Namespace, plan.HTTPRouteName, routeOwner, map[string]any{
		"parentRefs": []any{o.server.ref()}, "rules": []any{map[string]any{"matches": httpMatches(p.Rules)}},
	})
	o.authorization = projection(authorizationGVK, p.Namespace, plan.AuthorizationPolicyName, owner, map[string]any{
		"targetRef": o.route.ref(), "requiredAuthenticationRefs": []any{o.identity.ref()},
	})
	return o, nil
}

func projectionOwner(p PolicySpec) string {
	if p.ProjectionID != "" {
		return p.ProjectionID
	}
	return p.Name
}

func httpMatches(rules []HTTPRule) []any {
	matches := make([]any, 0, len(rules))
	for _, rule := range rules {
		pathType := rule.PathType
		if pathType == "" {
			pathType = PathTypeExact
		}
		matches = append(matches, map[string]any{
			"method": strings.ToUpper(rule.Method),
			"path":   map[string]any{"type": pathType, "value": rule.Path},
		})
	}
	return matches
}

func deleteMarkers(plan CompiledObjects, p PolicySpec) []DesiredObject {
	// Keep the default-deny Server when withdrawing a grant.
	var out []DesiredObject
	for _, resource := range []struct {
		gvk  schema.GroupVersionKind
		name string
	}{
		{identityGVK, plan.MeshTLSAuthName}, {authorizationGVK, plan.AuthorizationPolicyName}, {routeGVK, plan.HTTPRouteName},
	} {
		if resource.gvk == routeGVK && sharedDirect(p) {
			continue
		}
		if resource.name != "" {
			obj := projection(resource.gvk, p.Namespace, resource.name, projectionOwner(p), nil)
			obj.Delete = true
			out = append(out, obj)
		}
	}
	return out
}

// PolicyFromUnstructured extracts PolicySpec fields from an AppAccessPolicy-like object.
func PolicyFromUnstructured(u *unstructured.Unstructured) (PolicySpec, error) {
	if u == nil {
		return PolicySpec{}, fmt.Errorf("nil policy object")
	}
	p := PolicySpec{Name: u.GetName()}
	if ns, ok, _ := unstructured.NestedString(u.Object, "spec", "targetNamespace"); ok && ns != "" {
		p.Namespace = ns
	} else {
		p.Namespace = u.GetNamespace()
	}
	p.DesiredState, _, _ = unstructured.NestedString(u.Object, "spec", "desiredState")
	p.RouteMode, _, _ = unstructured.NestedString(u.Object, "spec", "routeMode")
	if port, ok, _ := unstructured.NestedInt64(u.Object, "spec", "serverPort"); ok {
		p.ServerPort = int32(port)
	}
	p.SourceSANamespace, _, _ = unstructured.NestedString(u.Object, "spec", "sourceServiceAccount", "namespace")
	p.SourceSAName, _, _ = unstructured.NestedString(u.Object, "spec", "sourceServiceAccount", "name")
	p.GatewaySAName, _, _ = unstructured.NestedString(u.Object, "spec", "gatewayServiceAccount", "name")
	rulesRaw, _, _ := unstructured.NestedSlice(u.Object, "spec", "rules")
	for _, r := range rulesRaw {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		rule := HTTPRule{}
		if v, ok := m["method"].(string); ok {
			rule.Method = v
		}
		if v, ok := m["path"].(string); ok {
			rule.Path = v
		}
		if v, ok := m["pathType"].(string); ok {
			rule.PathType = v
		}
		p.Rules = append(p.Rules, rule)
	}
	return p, nil
}
