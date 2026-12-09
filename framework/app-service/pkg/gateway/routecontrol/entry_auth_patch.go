package routecontrol

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

var entryPatchGVK = securityPolicyGVK.GroupVersion().WithKind("EnvoyPatchPolicy")

const (
	entrySourceNamespace = "gateway.olares.io/source-namespace"
	entrySourceName      = "gateway.olares.io/source-name"
)

func entryTenant(srr *srrv1alpha1.SharedRouteRegistry) string {
	return strings.TrimPrefix(autheliaNSForSRR(srr), "user-system-")
}

// Authelia and its mesh route accept only the canonical path. An old patch
// cannot authorize a new tenant while Gateway observes the two objects.
func entryCheckPath(owner string) string { return AutheliaVerifyPath + "/tenants/" + owner }

func entryPatchObject(gw GatewayRef, key client.ObjectKey) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(entryPatchGVK)
	obj.SetNamespace(gw.gatewayNamespace())
	obj.SetName("entry-auth-" + backendRouteID(key))
	return obj
}

func entryPatchSpec(gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) map[string]any {
	owner := entryTenant(srr)
	if owner == "" || !needsL4Authz(srr) {
		return nil
	}
	filter := "envoy.filters.http.ext_authz/securitypolicy/" + srr.Namespace + "/" + securityPolicyName(srr)
	selector := fmt.Sprintf("$..http_filters[?(@.name == '%s' && @.typed_config.http_service.path_override == '%s')].typed_config.http_service", filter, entryCheckPath(owner))
	patch := func(op, path string, value any) any {
		return map[string]any{
			"type":      "type.googleapis.com/envoy.config.listener.v3.Listener",
			"name":      gw.gatewayNamespace() + "/" + gw.gatewayName() + "/" + l4MTLSGatewaySectN,
			"operation": map[string]any{"op": op, "jsonPath": selector, "path": path, "value": value},
		}
	}
	return map[string]any{
		"targetRef": map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": gw.gatewayName()},
		"type":      "JSONPatch",
		"jsonPatches": []any{
			patch("add", "/authorization_request", map[string]any{"headers_to_add": []any{map[string]any{"key": "X-BFL-USER", "value": owner}}}),
			patch("replace", "/path_override", AutheliaVerifyPath),
		},
	}
}

func entryPatchSource(p client.Object) client.ObjectKey {
	a := p.GetAnnotations()
	return client.ObjectKey{Namespace: a[entrySourceNamespace], Name: a[entrySourceName]}
}

// The Gateway and the route live in different namespaces. Use an exact source
// key for reconciliation and deletion, including orphan events after restart.
func reconcileEntryPatch(ctx context.Context, c client.Client, gw GatewayRef, key client.ObjectKey, spec map[string]any) error {
	p := entryPatchObject(gw, key)
	err := c.Get(ctx, client.ObjectKeyFromObject(p), p)
	if apierrors.IsNotFound(err) {
		if spec == nil {
			return nil
		}
		p.SetLabels(map[string]string{ManagedByLabel: ManagedByValue})
		p.SetAnnotations(map[string]string{entrySourceNamespace: key.Namespace, entrySourceName: key.Name})
		p.Object["spec"] = spec
		return c.Create(ctx, p)
	}
	if err != nil {
		return err
	}
	if p.GetLabels()[ManagedByLabel] != ManagedByValue || entryPatchSource(p) != key {
		return fmt.Errorf("unexpected owner of EnvoyPatchPolicy %s", client.ObjectKeyFromObject(p))
	}
	if spec == nil {
		uid, rv := p.GetUID(), p.GetResourceVersion()
		return client.IgnoreNotFound(c.Delete(ctx, p, client.Preconditions{UID: &uid, ResourceVersion: &rv}))
	}
	if reflect.DeepEqual(p.Object["spec"], spec) {
		return nil
	}
	p.Object["spec"] = spec
	return c.Update(ctx, p)
}
