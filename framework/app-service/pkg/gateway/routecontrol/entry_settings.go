package routecontrol

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Only single-port Service aliases may be granted to a tenant. Their selected
// workloads are also the receivers of the two platform capability sets.
type settingsTarget struct {
	namespace, service, policy string
	port                       int32
}

var settingsTargets = [...]settingsTarget{
	{"os-protected", "settings-secrets", "gateway-settings-secrets", 8080},
	{authNamespace, "settings-vault", "gateway-settings-vault", 3010},
}

type settingsBinding struct {
	ServiceUID, GrantUID types.UID
}

func (b *EntryBinding) enrollSettings(ctx context.Context, c client.Client, ns *core.Namespace, pin types.UID) error {
	for i, dst := range settingsTargets {
		id, err := receiverUID(ctx, c, dst.namespace, dst.service, dst.port)
		if err != nil {
			return err
		}
		g, err := boundReceiverGrant(ctx, c, ns, *b, pin, dst.namespace, "entry-"+dst.service+"-"+ns.Name, entryServiceGrant(ns.Name, dst.service))
		if err != nil {
			return err
		}
		b.Settings[i] = settingsBinding{ServiceUID: id, GrantUID: g.GetUID()}
	}
	return nil
}

func (b EntryBinding) verifySettings(ctx context.Context, c client.Reader, ns *core.Namespace, pin types.UID, now time.Time) error {
	digest, err := access.GatewayDigest(ctx, c)
	if err != nil {
		return err
	}
	for i, dst := range settingsTargets {
		g := new(unstructured.Unstructured)
		g.SetGroupVersionKind(referenceGrantGVK)
		if err := c.Get(ctx, client.ObjectKey{Namespace: dst.namespace, Name: "entry-" + dst.service + "-" + ns.Name}, g); err != nil {
			return err
		}
		if _, err := checkReceiverGrant(g, ns, b, pin, entryServiceGrant(ns.Name, dst.service)); err != nil || g.GetUID() != b.Settings[i].GrantUID {
			return fmt.Errorf("unbound Settings grant %s", dst.service)
		}
		if id, err := receiverUID(ctx, c, dst.namespace, dst.service, dst.port); err != nil || id != b.Settings[i].ServiceUID {
			return fmt.Errorf("unbound Settings Service %s", dst.service)
		}
		if err := dst.applied(ctx, c, digest, now); err != nil {
			return err
		}
	}
	return nil
}

// Do not expose a new route while Linkerd is still using the workload default.
func (dst settingsTarget) applied(ctx context.Context, c client.Reader, digest string, now time.Time) error {
	release, err := access.GatewayRelease(dst.policy)
	if err != nil {
		return err
	}
	for _, obj := range []*unstructured.Unstructured{release.Set, release.Policy} {
		expected := *obj
		*obj = unstructured.Unstructured{}
		obj.SetGroupVersionKind(expected.GroupVersionKind())
		if err := c.Get(ctx, client.ObjectKeyFromObject(&expected), obj); err != nil {
			return err
		}
		if obj.GetDeletionTimestamp() != nil || !access.SameSpec(&expected, obj) {
			return fmt.Errorf("unexpected Settings grant %s", obj.GetName())
		}
	}
	ids, current := release.ObservedBindings(now)
	published, err := access.PublishedReceiver(release.Set)
	want := entryReceivers[dst.service]
	if !current || ids[defaultGatewayNS] != digest || err != nil || published.Namespace != dst.namespace || published.Account != want.account ||
		published.TargetPort != dst.port || published.Port != dst.port || published.Selector["app"] != want.app || len(published.Selector) != 1 {
		return fmt.Errorf("Settings grant %s not applied", dst.policy)
	}
	var deployment apps.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: dst.namespace, Name: want.deployment}, &deployment); err != nil {
		return err
	}
	var sa core.ServiceAccount
	if err := c.Get(ctx, client.ObjectKey{Namespace: dst.namespace, Name: want.account}, &sa); err != nil {
		return err
	}
	if deployment.DeletionTimestamp != nil || deployment.UID != published.WorkloadUID || sa.UID != published.AccountUID || sa.DeletionTimestamp != nil {
		return fmt.Errorf("Settings receiver identity changed")
	}
	return nil
}

func (b EntryBinding) settingsRules(route, policy *unstructured.Unstructured) error {
	// The Entry listener removes client identity headers before ext_authz.
	// RBAC runs after ext_authz, so require both authenticated claims.
	headers := []any{}
	for _, name := range []string{"remote-user", "x-bfl-user"} {
		headers = append(headers, map[string]any{"name": name, "values": []any{b.Owner}})
	}
	authz := map[string]any{"defaultAction": "Deny", "rules": []any{map[string]any{
		"name": "settings-owner", "action": "Allow", "principal": map[string]any{"headers": headers},
	}}}
	if err := unstructured.SetNestedMap(policy.Object, authz, "spec", "authorization"); err != nil {
		return err
	}
	rules, _, err := unstructured.NestedSlice(route.Object, "spec", "rules")
	if err != nil {
		return err
	}
	for i, dst := range settingsTargets {
		if b.Settings[i].ServiceUID == "" || b.Settings[i].GrantUID == "" {
			return fmt.Errorf("missing Settings receiver %s", dst.service)
		}
		release, err := access.GatewayRelease(dst.policy)
		if err != nil {
			return err
		}
		permissions, err := access.PolicyMatches(release.Set, release.Policy, nil)
		if err != nil {
			return err
		}
		var matches []any
		for _, m := range permissions {
			match, err := dst.match(m, b.Owner)
			if err != nil {
				return err
			}
			matches = append(matches, match)
		}
		peer := entryReceivers[dst.service].account + "." + dst.namespace + ".serviceaccount.identity.os-mesh.cluster.local"
		rules = append(rules, map[string]any{
			"matches":     matches,
			"backendRefs": []any{entryBackend(dst.namespace, dst.service, dst.port)},
			"timeouts":    businessTimeouts(),
			"filters": []any{
				map[string]any{"type": "RequestHeaderModifier", "requestHeaderModifier": map[string]any{
					"remove": []any{"authorization", "cookie", "x-authorization", "proxy-authorization", "remote-user", "remote-groups", "x-original-url", "x-original-method", "x-forwarded-user", "x-http-method-override", "x-method-override", "x-http-method", "l5d-dst-override", "l5d-client-id", "x-envoy-original-path", "x-rewrite-url"},
					"set":    []any{map[string]any{"name": "l5d-require-id", "value": peer}},
				}},
				map[string]any{"type": "ResponseHeaderModifier", "responseHeaderModifier": map[string]any{
					"set": []any{map[string]any{"name": "cache-control", "value": "no-store"}},
				}},
			},
		})
	}
	// Exact and regex matches take precedence over these reserved prefixes.
	rules = append(rules, map[string]any{
		"matches": []any{
			map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/admin"}},
			map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/vault"}},
		},
		"filters": []any{map[string]any{"type": "ExtensionRef", "extensionRef": map[string]any{
			"group": securityPolicyGVK.Group, "kind": "HTTPRouteFilter", "name": "settings-deny",
		}}},
	})
	return unstructured.SetNestedSlice(route.Object, rules, "spec", "rules")
}

func (dst settingsTarget) match(m access.HTTPMatch, owner string) (map[string]any, error) {
	kind, path, err := m.GatewayPath()
	if err != nil {
		return nil, err
	}
	original := strings.TrimPrefix(path, "^")
	if dst.service == "settings-vault" {
		// The shared listener grants a pattern. Each tenant's Gateway rule
		// may only narrow it to the authenticated owner's exact resource.
		value := "/vault/trust_device/" + owner
		if ok, err := regexp.MatchString(path, value); err != nil || !ok || m.Method != "GET" {
			return nil, fmt.Errorf("invalid Vault grant")
		}
		kind, path, original = "Exact", value, regexp.QuoteMeta(value)+"$"
	}
	// HTTPRoute path matching alone ignores the query string. Bind to the
	// original request supplied by the authenticated L4 proxy as well.
	headers := []any{
		map[string]any{"type": "Exact", "name": "x-original-method", "value": m.Method},
		map[string]any{"type": "RegularExpression", "name": "x-original-url", "value": "^https?://[^/?#]+" + original},
	}
	if m.Method != "GET" {
		headers = append(headers, map[string]any{"type": "RegularExpression", "name": "content-type", "value": "(?i)^application/json( *;.*)?$"})
	}
	return map[string]any{"method": m.Method, "path": map[string]any{"type": kind, "value": path}, "headers": headers}, nil
}
