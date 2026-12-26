package routecontrol

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func legacyGatewayReference(ctx context.Context, c client.Reader, secret string) (bool, error) {
	gw := &unstructured.Unstructured{}
	gw.SetGroupVersionKind(gatewayGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: defaultGatewayNS, Name: defaultGatewayName}, gw); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	listeners, _, err := unstructured.NestedSlice(gw.Object, "spec", "listeners")
	for _, raw := range listeners {
		l, _ := raw.(map[string]any)
		if l["port"] == int64(443) && listenerCertRef(l) == secret {
			return true, nil
		}
	}
	return false, err
}

// Only retire listeners produced by the old controller. Keep an unrecognized
// listener, stale status or pending route intact until the dependency clears.
func (r *EntranceTLSListenerReconciler) retireHTTPS(ctx context.Context) (reconcile.Result, error) {
	wait := reconcile.Result{RequeueAfter: entranceTLSRequeueDelay}
	var gw unstructured.Unstructured
	gw.SetGroupVersionKind(gatewayGVK)
	if err := r.Client.Get(ctx, client.ObjectKey{Namespace: defaultGatewayNS, Name: defaultGatewayName}, &gw); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	listeners, _, err := unstructured.NestedSlice(gw.Object, "spec", "listeners")
	if err != nil {
		return wait, err
	}
	status, _, err := unstructured.NestedSlice(gw.Object, "status", "listeners")
	if err != nil {
		return wait, err
	}
	keep := make([]any, 0, len(listeners))
	var old []map[string]any
	var entry bool
	for _, raw := range listeners {
		l, _ := raw.(map[string]any)
		if l["name"] == businessSection && l["port"] == int64(8443) {
			entry = true
		}
		if l["protocol"] == "HTTPS" && l["port"] == int64(443) {
			old = append(old, l)
		} else {
			keep = append(keep, raw)
		}
	}
	if len(old) == 0 || !entry {
		return reconcile.Result{}, nil
	}
	if gw.GetUID() == "" || gw.GetAnnotations()["meta.helm.sh/release-namespace"] != authNamespace || gw.GetDeletionTimestamp() != nil || gw.GetResourceVersion() == "" || gw.GetAnnotations()["meta.helm.sh/release-name"] != "os-framework" {
		return wait, nil
	}
	if err := entryGatewayReady(ctx, r.Client, true); err != nil {
		return wait, err
	}
	for _, l := range old {
		// The installer placeholder never had a usable certificate.
		if l["name"] == defaultGatewaySectN && listenerCertRef(l) == gatewayTLSSecretName && l["hostname"] == nil {
			continue
		}
		if !unusedHTTPS(status, l["name"], gw.GetGeneration()) {
			return wait, nil
		}
		secret := listenerCertRef(l)
		if !strings.HasPrefix(secret, sharedEntranceTLSPrefix) {
			return wait, nil
		}
		var cert core.Secret
		if err := r.Client.Get(ctx, client.ObjectKey{Namespace: defaultGatewayNS, Name: secret}, &cert); err != nil {
			return wait, err
		}
		if !managedHTTPS(l, &cert) {
			return wait, nil
		}
	}
	var routes unstructured.UnstructuredList
	routes.SetGroupVersionKind(gatewayGVK.GroupVersion().WithKind("HTTPRouteList"))
	if err := r.Client.List(ctx, &routes); err != nil {
		return wait, err
	}
	if routes.GetContinue() != "" {
		return wait, fmt.Errorf("incomplete gateway route inventory")
	}
	for i := range routes.Items {
		if usesPublicGateway(&routes.Items[i], old) {
			return wait, nil
		}
	}
	// During rolling replacement wait for every old injected Pod, including
	// terminating Pods whose connections may still be draining.
	var pods core.PodList
	if err := r.Client.List(ctx, &pods); err != nil {
		return wait, err
	}
	if pods.Continue != "" {
		return wait, fmt.Errorf("incomplete caller inventory")
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Status.Phase == core.PodSucceeded || pod.Status.Phase == core.PodFailed {
			continue
		}
		for _, v := range pod.Spec.Volumes {
			if v.Secret != nil && strings.HasPrefix(v.Secret.SecretName, constants.MeshInTLSSecretNamePrefix) {
				return wait, nil
			}
		}
	}
	patch := client.MergeFromWithOptions(gw.DeepCopy(), client.MergeFromWithOptimisticLock{})
	if err := unstructured.SetNestedSlice(gw.Object, keep, "spec", "listeners"); err != nil {
		return wait, err
	}
	return reconcile.Result{}, r.Client.Patch(ctx, &gw, patch)
}

func unusedHTTPS(status []any, name any, generation int64) bool {
	for _, raw := range status {
		l, _ := raw.(map[string]any)
		if l["name"] != name {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(l, "conditions")
		return generation > 0 && l["attachedRoutes"] == int64(0) && entryConditions(conditions, generation, "Programmed")
	}
	return false
}

func managedHTTPS(l map[string]any, s *core.Secret) bool {
	name, _ := l["name"].(string)
	host, _ := l["hostname"].(string)
	if len(s.Data[core.TLSCertKey]) == 0 || len(s.Data[core.TLSPrivateKeyKey]) == 0 || s.DeletionTimestamp != nil || s.Type != core.SecretTypeTLS || s.Labels[ManagedByLabel] != ManagedByValue || s.Name != listenerCertRef(l) || s.Annotations[annotationTLSContentHash] != tlsMaterialHash(string(s.Data[core.TLSCertKey]), string(s.Data[core.TLSPrivateKeyKey])) {
		return false
	}
	if domain := s.Labels[labelTLSCustomDomain]; domain != "" {
		return strings.HasPrefix(s.Name, customDomainTLSPrefix) && strings.HasPrefix(name, "https-custom-") && host == domain && reflect.DeepEqual(l, customDomainListenerObject(name, domain, s.Name))
	}
	v := s.Labels[labelTLSViewer]
	base, ok := strings.CutPrefix(host, "*."+v+".")
	return ok && v != "" && base != "" && (name == "https" || name == httpsListenerName(v)) && s.Name == sharedEntranceTLSName(v) && s.Annotations[annotationTLSSourceNS] == userSpacePrefix+v && reflect.DeepEqual(l, httpsListenerObject(name, v, base, s.Name))
}

func usesPublicGateway(route *unstructured.Unstructured, listeners []map[string]any) bool {
	parents, _, err := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if err != nil {
		return true
	}
	for _, raw := range parents {
		p, _ := raw.(map[string]any)
		ns := p["namespace"]
		if ns == nil {
			ns = route.GetNamespace()
		}
		if ns != defaultGatewayNS || p["name"] != defaultGatewayName || p["kind"] != nil && p["kind"] != "Gateway" {
			continue
		}
		if port := p["port"]; port != nil && port != int64(443) {
			continue
		}
		for _, l := range listeners {
			if p["sectionName"] == nil || p["sectionName"] == l["name"] {
				return true
			}
		}
	}
	return false
}
