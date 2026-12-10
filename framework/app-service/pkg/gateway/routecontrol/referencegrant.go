package routecontrol

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

const referenceGrantAPIVersion = "gateway.networking.k8s.io/v1beta1"

var referenceGrantGVK = schema.GroupVersionKind{
	Group:   "gateway.networking.k8s.io",
	Version: "v1beta1",
	Kind:    "ReferenceGrant",
}

const backendRouteLabel = "gateway.olares.io/backend-route"

func backendRouteID(key client.ObjectKey) string {
	digest := sha256.Sum256([]byte(key.Namespace + "/" + key.Name))
	return fmt.Sprintf("%x", digest[:16])
}

// Each route owns a separate cross-namespace grant, including when several
// routes have the same source namespace and reference different Services.
func applyReferenceGrant(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry, upstreamNS, serviceName string) error {
	key := client.ObjectKeyFromObject(srr)
	if upstreamNS == srr.Namespace || serviceName == "" {
		upstreamNS = ""
	}
	if err := pruneBackendGrants(ctx, c, key, upstreamNS); err != nil || upstreamNS == "" {
		return err
	}
	desired := backendReferenceGrant(srr, upstreamNS, serviceName)
	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(referenceGrantGVK)
	err := c.Get(ctx, client.ObjectKeyFromObject(desired), current)
	if apierrors.IsNotFound(err) {
		return c.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if current.GetLabels()[ManagedByLabel] != ManagedByValue || current.GetLabels()[backendRouteLabel] != backendRouteID(key) || current.GetLabels()[InstanceLabel] != srr.Name {
		return fmt.Errorf("unexpected owner of backend ReferenceGrant %s", client.ObjectKeyFromObject(current))
	}
	if !unstructuredSpecEqual(current.Object["spec"], desired.Object["spec"]) {
		current.Object["spec"] = desired.Object["spec"]
		return c.Update(ctx, current)
	}
	return nil
}

func backendReferenceGrant(srr *srrv1alpha1.SharedRouteRegistry, upstreamNS, serviceName string) *unstructured.Unstructured {
	id := backendRouteID(client.ObjectKeyFromObject(srr))
	name := "allow-httproute-" + id
	desired := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": referenceGrantAPIVersion,
		"kind":       "ReferenceGrant",
		"metadata": map[string]any{
			"name":      name,
			"namespace": upstreamNS,
			"labels": map[string]any{
				ManagedByLabel:    ManagedByValue,
				backendRouteLabel: id,
				InstanceLabel:     srr.Name,
			},
		},
		"spec": map[string]any{
			"from": []any{
				map[string]any{
					"group":     "gateway.networking.k8s.io",
					"kind":      "HTTPRoute",
					"namespace": srr.Namespace,
				},
			},
			"to": []any{
				map[string]any{
					"group": "",
					"kind":  "Service",
					"name":  serviceName,
				},
			},
		},
	}}
	desired.SetGroupVersionKind(referenceGrantGVK)
	return desired
}

// A ReferenceGrant lives outside its route's namespace, so Kubernetes cannot
// garbage-collect it with an owner reference. Withdraw only this route's grants.
func pruneBackendGrants(ctx context.Context, c client.Client, key client.ObjectKey, keepNamespace string) error {
	id := backendRouteID(key)
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(referenceGrantGVK.GroupVersion().WithKind("ReferenceGrantList"))
	if err := c.List(ctx, list, client.MatchingLabels{ManagedByLabel: ManagedByValue, backendRouteLabel: id}); err != nil {
		if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	var result error
	for i := range list.Items {
		grant := &list.Items[i]
		if grant.GetNamespace() == keepNamespace || grant.GetName() != "allow-httproute-"+id || grant.GetLabels()[InstanceLabel] != key.Name {
			continue
		}
		uid, rv := grant.GetUID(), grant.GetResourceVersion()
		result = errors.Join(result, client.IgnoreNotFound(c.Delete(ctx, grant, client.Preconditions{UID: &uid, ResourceVersion: &rv})))
	}
	return result
}

// jwksReferenceGrantName derives a stable ReferenceGrant name in
// CallerJWTJWKSServiceNamespace allowing SecurityPolicy in srr.Namespace to
// reference the caller-jwt-jwks Service (WI-OC-JWKS-RG-01).
func jwksReferenceGrantName(srr *srrv1alpha1.SharedRouteRegistry) string {
	const prefix = "allow-securitypolicy-jwks-"
	raw := prefix + srr.Namespace
	if len(raw) <= 63 {
		return raw
	}
	return strings.TrimRight(raw[:63], "-")
}

func applyJWKSReferenceGrant(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	if srr == nil {
		return fmt.Errorf("srr is nil")
	}
	if isApplicationSRR(srr) {
		if err := deleteJWKSReferenceGrantOnly(ctx, c, srr); err != nil {
			return err
		}
		if srrAuthMode(srr) == gateway.AuthModeNone {
			return deleteAutheliaReferenceGrant(ctx, c, srr)
		}
		return applyAutheliaReferenceGrant(ctx, c, srr)
	}
	if err := deleteAutheliaReferenceGrant(ctx, c, srr); err != nil {
		return err
	}
	return applyJWKSReferenceGrantOnly(ctx, c, srr)
}

func applyJWKSReferenceGrantOnly(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	name := jwksReferenceGrantName(srr)
	ns := CallerJWTJWKSServiceNamespace
	desired := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": referenceGrantAPIVersion,
		"kind":       "ReferenceGrant",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
			"labels": map[string]any{
				ManagedByLabel: ManagedByValue,
				InstanceLabel:  srr.Name,
			},
		},
		"spec": map[string]any{
			"from": []any{
				map[string]any{
					"group":     "gateway.envoyproxy.io",
					"kind":      "SecurityPolicy",
					"namespace": srr.Namespace,
				},
			},
			"to": []any{
				map[string]any{
					"group": "",
					"kind":  "Service",
					"name":  CallerJWTJWKSServiceName,
				},
			},
		},
	}}
	desired.SetGroupVersionKind(referenceGrantGVK)

	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(referenceGrantGVK)
	err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, current)
	switch {
	case apierrors.IsNotFound(err):
		return c.Create(ctx, desired)
	case err != nil:
		return err
	}
	if !unstructuredSpecEqual(current.Object["spec"], desired.Object["spec"]) {
		current.Object["spec"] = desired.Object["spec"]
		labels := current.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels[ManagedByLabel] = ManagedByValue
		labels[InstanceLabel] = srr.Name
		current.SetLabels(labels)
		return c.Update(ctx, current)
	}
	return nil
}

func deleteJWKSReferenceGrant(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	if srr == nil {
		return nil
	}
	if err := deleteJWKSReferenceGrantOnly(ctx, c, srr); err != nil {
		return err
	}
	return deleteAutheliaReferenceGrant(ctx, c, srr)
}

func deleteJWKSReferenceGrantOnly(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	// A ReferenceGrant authorizes the source namespace. An application route
	// or a retiring Shared route must not withdraw it from surviving routes.
	var routes srrv1alpha1.SharedRouteRegistryList
	if err := c.List(ctx, &routes, client.InNamespace(srr.Namespace)); err != nil {
		return fmt.Errorf("list routes before deleting JWKS ReferenceGrant for %s: %w", srr.Namespace, err)
	}
	for i := range routes.Items {
		other := &routes.Items[i]
		if other.Name != srr.Name && other.DeletionTimestamp.IsZero() && !isApplicationSRR(other) && isGatewayModeSRR(other) {
			return nil
		}
	}
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(referenceGrantGVK)
	obj.SetName(jwksReferenceGrantName(srr))
	obj.SetNamespace(CallerJWTJWKSServiceNamespace)
	if err := c.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete JWKS ReferenceGrant %s/%s: %w", obj.GetNamespace(), obj.GetName(), err)
	}
	return nil
}

func autheliaNSForSRR(srr *srrv1alpha1.SharedRouteRegistry) string {
	if srr == nil || srr.Annotations == nil {
		return ""
	}
	user := strings.TrimSpace(srr.Annotations[gateway.AnnotationExtAuthUser])
	ns := "user-system-" + user
	if len(validation.IsDNS1123Label(user)) != 0 || len(validation.IsDNS1123Label(ns)) != 0 {
		return ""
	}
	return ns
}

func autheliaReferenceGrantName(srr *srrv1alpha1.SharedRouteRegistry) string {
	// The grant is per entrance: removing an unrelated no-auth route in
	// the same namespace must not withdraw a protected route's grant.
	return "allow-authelia-" + backendRouteID(client.ObjectKeyFromObject(srr))
}

// applyAutheliaReferenceGrant allows SecurityPolicy in the app namespace to
// reference only the Auth service selected by the installed tenant contract.
func applyAutheliaReferenceGrant(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	ns, err := entryAuthNamespace(ctx, c, srr)
	if err != nil {
		return err
	}
	if ns == "" {
		return fmt.Errorf("application SRR %s/%s missing %s for Authelia ReferenceGrant",
			srr.Namespace, srr.Name, gateway.AnnotationExtAuthUser)
	}
	if err := pruneAuthReferenceGrants(ctx, c, client.ObjectKeyFromObject(srr), ns); err != nil {
		return err
	}
	name := autheliaReferenceGrantName(srr)
	desired := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": referenceGrantAPIVersion,
		"kind":       "ReferenceGrant",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
			"labels": map[string]any{
				ManagedByLabel: ManagedByValue,
				InstanceLabel:  srr.Name,
			},
		},
		"spec": map[string]any{
			"from": []any{
				map[string]any{
					"group":     "gateway.envoyproxy.io",
					"kind":      "SecurityPolicy",
					"namespace": srr.Namespace,
				},
				map[string]any{
					"group":     "gateway.networking.k8s.io",
					"kind":      "HTTPRoute",
					"namespace": srr.Namespace,
				},
			},
			"to": []any{
				map[string]any{
					"group": "",
					"kind":  "Service",
					"name":  AutheliaBackendServiceName,
				},
			},
		},
	}}
	desired.SetGroupVersionKind(referenceGrantGVK)

	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(referenceGrantGVK)
	err = c.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, current)
	switch {
	case apierrors.IsNotFound(err):
		return c.Create(ctx, desired)
	case err != nil:
		return err
	}
	if current.GetLabels()[ManagedByLabel] != ManagedByValue || current.GetLabels()[InstanceLabel] != srr.Name {
		return fmt.Errorf("unexpected owner of Authelia ReferenceGrant %s", client.ObjectKeyFromObject(current))
	}
	if !unstructuredSpecEqual(current.Object["spec"], desired.Object["spec"]) {
		current.Object["spec"] = desired.Object["spec"]
		return c.Update(ctx, current)
	}
	return nil
}

func deleteAutheliaReferenceGrant(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	return pruneAuthReferenceGrants(ctx, c, client.ObjectKeyFromObject(srr), "")
}

func pruneAuthReferenceGrants(ctx context.Context, c client.Client, key client.ObjectKey, keep string) error {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(referenceGrantGVK.GroupVersion().WithKind("ReferenceGrantList"))
	if err := c.List(ctx, list, client.MatchingLabels{ManagedByLabel: ManagedByValue, InstanceLabel: key.Name}); err != nil {
		return client.IgnoreNotFound(err)
	}
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetName() != "allow-authelia-"+backendRouteID(key) || obj.GetNamespace() == keep {
			continue
		}
		uid, version := obj.GetUID(), obj.GetResourceVersion()
		if err := client.IgnoreNotFound(c.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &version})); err != nil {
			return err
		}
	}
	return nil
}

func unstructuredSpecEqual(a, b any) bool {
	am, okA := a.(map[string]any)
	bm, okB := b.(map[string]any)
	if !okA || !okB {
		return false
	}
	return fmt.Sprintf("%v", am) == fmt.Sprintf("%v", bm)
}
