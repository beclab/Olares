package projection

import (
	"context"
	"net/netip"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The node CLI has no mesh identity. Provider still authenticates the original
// SA token and authorizes the API path. Never exempt the shared provider port.
func (w Worker) provider(ctx context.Context) ([]unstructured.Unstructured, error) {
	control, err := w.Registry.VerifyExecutor(ctx, w.Installation, w.Executor)
	if err != nil {
		return nil, err
	}
	nodes, err := w.Registry.Client.CoreV1().Nodes().List(ctx, meta.ListOptions{})
	if err != nil {
		return nil, err
	}
	return providerRoutes(control, nodes), nil
}

func providerRoutes(control *core.Namespace, nodes *core.NodeList) []unstructured.Unstructured {
	const ns = "os-framework"
	const server = "system-provider"
	parent := object{"group": policyGroup, "kind": "Server", "name": server}
	out := []unstructured.Unstructured{resource(policyGroup+"/v1beta3", "Server", ns, server, object{
		"port": int64(28080), "accessPolicy": "deny", "proxyProtocol": "unknown",
		"podSelector": object{"matchLabels": object{"app": server}},
	})}
	add := func(name, kind string, rule, auth object) {
		out = append(out, resource(gatewayGroup+"/v1", "HTTPRoute", ns, name, object{"parentRefs": []any{parent}, "rules": []any{rule}}),
			resource(policyGroup+"/v1alpha1", kind, ns, name, auth),
			resource(policyGroup+"/v1alpha1", "AuthorizationPolicy", ns, name, object{
				"targetRef":                  object{"group": gatewayGroup, "kind": "HTTPRoute", "name": name},
				"requiredAuthenticationRefs": []any{object{"group": policyGroup, "kind": kind, "name": name}},
			}))
	}
	add("provider-mesh", "MeshTLSAuthentication", object{"matches": []any{object{"path": object{"type": "PathPrefix", "value": "/"}}}}, object{"identities": []any{"*.serviceaccount.identity.os-mesh.cluster.local"}})
	addr, err := netip.ParseAddr(control.Annotations[access.Group+"/entry-hosts"])
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() || nodes.Continue != "" || nodes.RemainingItemCount != nil && *nodes.RemainingItemCount != 0 {
		return out
	}
	var matched bool
	for _, node := range nodes.Items {
		for _, ip := range node.Status.Addresses {
			if ip.Type != core.NodeInternalIP || ip.Address != addr.String() {
				continue
			}
			if matched || node.UID == "" || node.DeletionTimestamp != nil || string(node.UID) != control.Annotations[access.Group+"/entry-node-uid"] {
				return out
			}
			matched = true
		}
	}
	if matched {
		match := object{"method": "POST", "path": object{"type": "RegularExpression", "value": "^/cli/api/reset/[a-z0-9]([-a-z0-9]*[a-z0-9])?/password$"},
			"headers": []any{object{"type": "Exact", "name": "X-Forwarded-Host", "value": "auth-provider-svc.os-framework:28080"}}}
		add("provider-cli-reset", "NetworkAuthentication", object{"matches": []any{match}}, object{"networks": []any{object{"cidr": addr.String() + "/32"}}})
	}
	return out
}
