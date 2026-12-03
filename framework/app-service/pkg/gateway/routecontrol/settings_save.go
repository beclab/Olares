package routecontrol

import (
	"context"
	"fmt"
	"reflect"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

const (
	settingsSaveEntrance    = "app-olares-app-settings"
	settingsSaveNamespace   = "os-framework"
	settingsSaveService     = "app-service-settings"
	settingsSavePort        = 6755
	settingsSavePolicy      = "settings-system-envs-gateway-save"
	settingsSavePath        = "/api/env/systemenvs"
	settingsSaveBackendPath = "/app-service/v1/settings/systemenvs"
)

func isSettingsSaveEntrance(gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) bool {
	if srr == nil || srr.Name != settingsSaveEntrance || !needsL4Authz(srr) ||
		gw.gatewayNamespace() != defaultGatewayNS || gw.gatewayName() != defaultGatewayName {
		return false
	}
	tenant := srr.Annotations[gateway.AnnotationExtAuthUser]
	owner := metav1.GetControllerOf(srr)
	return tenant != "" && srr.Namespace == "user-space-"+tenant &&
		owner != nil && owner.Kind == "Application" && owner.APIVersion == "app.bytetrade.io/v1alpha1" &&
		owner.Name == srr.Namespace+"-olares-app" && owner.UID != "" &&
		srr.Labels[ManagedByLabel] == ManagedByValue && srr.Labels[InstanceLabel] == "olares-app" &&
		srr.Labels["gateway.olares.io/appid"] == "olares-app" && srr.Labels["gateway.olares.io/entrance"] == "settings" &&
		(srr.Spec.Upstream.ServiceNamespace == "" || srr.Spec.Upstream.ServiceNamespace == srr.Namespace) &&
		srr.Spec.Upstream.ServiceName == "settings-service" && srr.Spec.Upstream.Port == 80
}

func settingsSaveRule(base map[string]any, ready bool) map[string]any {
	matches := make([]any, 0, len(base["matches"].([]any)))
	for _, raw := range base["matches"].([]any) {
		match := copyAnyStringMap(raw.(map[string]any))
		match["path"] = map[string]any{"type": "Exact", "value": settingsSavePath}
		match["method"] = "PUT"
		matches = append(matches, match)
	}
	rule := map[string]any{"matches": matches}
	if !ready {
		// A rule without a backend returns an error without forwarding the write
		// to the legacy handler, which logs the request body.
		return rule
	}
	rule["backendRefs"] = []any{map[string]any{
		"group": "", "kind": "Service", "namespace": settingsSaveNamespace,
		"name": settingsSaveService, "port": int64(settingsSavePort), "weight": int64(1),
	}}
	rule["timeouts"] = base["timeouts"]
	rule["filters"] = append(append([]any{}, base["filters"].([]any)...), map[string]any{
		"type": "URLRewrite",
		"urlRewrite": map[string]any{"path": map[string]any{
			"type": "ReplaceFullPath", "replaceFullPath": settingsSaveBackendPath,
		}},
	})
	return rule
}

func readySettingsSaveBackend(ctx context.Context, c client.Client) (*meshTransportBackend, error) {
	var svc corev1.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: settingsSaveNamespace, Name: settingsSaveService}, &svc); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	expected := map[string]string{"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required"}
	if !svc.DeletionTimestamp.IsZero() || svc.Spec.Type != corev1.ServiceTypeClusterIP ||
		!reflect.DeepEqual(svc.Spec.Selector, expected) || len(svc.Spec.Ports) != 1 {
		return nil, fmt.Errorf("unexpected Settings save Service contract")
	}
	port := svc.Spec.Ports[0]
	if port.Port != settingsSavePort || port.TargetPort.IntValue() != settingsSavePort ||
		port.Protocol != corev1.ProtocolTCP || port.AppProtocol == nil || *port.AppProtocol != "http" {
		return nil, fmt.Errorf("unexpected Settings save Service port")
	}
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(ctx, client.ObjectKey{Namespace: settingsSaveNamespace, Name: settingsSavePolicy}, route); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	if !settingsSavePolicyAccepted(route) {
		return nil, nil
	}
	backend, err := transportBackend(ctx, c, &svc, settingsSavePort)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(backend.targetPorts, []netv1.NetworkPolicyPort{meshTransportPort(4143), meshTransportPort(settingsSavePort)}) {
		return nil, fmt.Errorf("unexpected Settings save endpoint ports")
	}
	return &backend, nil
}

func settingsSavePolicyAccepted(route *unstructured.Unstructured) bool {
	if !route.GetDeletionTimestamp().IsZero() {
		return false
	}
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if !reflect.DeepEqual(rules, []any{map[string]any{"matches": []any{map[string]any{
		"method": "PUT", "path": map[string]any{"type": "Exact", "value": settingsSaveBackendPath},
	}}}}) {
		return false
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	for _, raw := range parents {
		parent, _ := raw.(map[string]any)
		ref, _, _ := unstructured.NestedMap(parent, "parentRef")
		conditions, _, _ := unstructured.NestedSlice(parent, "conditions")
		if parent["controllerName"] != "linkerd.io/policy-controller" ||
			ref["group"] != "policy.linkerd.io" || ref["kind"] != "Server" || ref["name"] != "app-service-api" ||
			(ref["namespace"] != nil && ref["namespace"] != settingsSaveNamespace) {
			continue
		}
		for _, raw := range conditions {
			condition, _ := raw.(map[string]any)
			observed, present, err := unstructured.NestedInt64(condition, "observedGeneration")
			// Older Linkerd controllers omit observedGeneration. The live
			// rule still has to match the complete, exact Settings contract.
			if err == nil && (!present || observed == route.GetGeneration()) &&
				condition["type"] == "Accepted" && condition["status"] == "True" {
				return true
			}
		}
	}
	return false
}

func reconcileSettingsSaveGrant(ctx context.Context, c client.Client, key client.ObjectKey, keep bool) error {
	if key.Name != settingsSaveEntrance {
		return nil
	}
	labels := transportLabels(key)
	name := "allow-settings-save-" + labels[routeTransportLabel]
	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(referenceGrantGVK)
	err := c.Get(ctx, client.ObjectKey{Namespace: settingsSaveNamespace, Name: name}, current)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil && !reflect.DeepEqual(current.GetLabels(), labels) {
		return fmt.Errorf("unexpected owner of Settings save ReferenceGrant")
	}
	if !keep {
		if err == nil {
			uid := current.GetUID()
			return client.IgnoreNotFound(c.Delete(ctx, current, client.Preconditions{UID: &uid}))
		}
		return nil
	}
	spec := settingsSaveGrantSpec(key)
	if apierrors.IsNotFound(err) {
		current.SetName(name)
		current.SetNamespace(settingsSaveNamespace)
		current.SetLabels(labels)
		current.Object["spec"] = spec
		return c.Create(ctx, current)
	}
	if !unstructuredSpecEqual(current.Object["spec"], spec) {
		current.Object["spec"] = spec
		return c.Update(ctx, current)
	}
	return nil
}

func settingsSaveGrantSpec(key client.ObjectKey) map[string]any {
	return map[string]any{
		"from": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "namespace": key.Namespace}},
		"to":   []any{map[string]any{"group": "", "kind": "Service", "name": settingsSaveService}},
	}
}
