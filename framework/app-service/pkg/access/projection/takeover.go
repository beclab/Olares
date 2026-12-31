package projection

import (
	"context"
	"fmt"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

// LegacyTakeover distinguishes the original bootstrap migration from
// ordinary receiver projection. Other namespaces keep their baseline owner.
func LegacyTakeover(ns string) bool { return ns == "os-framework" || ns == "os-protected" }

var egressNetworks = schema.GroupVersionResource{Group: policyGroup, Version: "v1alpha1", Resource: "egressnetworks"}

// Revoke grants before removing their authenticators and deny listeners.
// Gateway API routes are shared with the ingress controller.
var takeoverResources = []schema.GroupVersionResource{
	resources["AuthorizationPolicy"],
	{Group: policyGroup, Version: "v1beta1", Resource: "serverauthorizations"},
	resources["HTTPRoute"],
	{Group: gatewayGroup, Version: "v1", Resource: "grpcroutes"},
	{Group: gatewayGroup, Version: "v1", Resource: "tlsroutes"},
	{Group: policyGroup, Version: "v1alpha1", Resource: "httplocalratelimitpolicies"},
	resources["MeshTLSAuthentication"],
	resources["NetworkAuthentication"],
	egressNetworks,
	resources["Server"],
}

func meshRoute(o *unstructured.Unstructured) bool {
	refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "parentRefs")
	// A mixed route also serves a Gateway. Never delete it as a unit.
	for _, raw := range refs {
		p, _ := raw.(map[string]any)
		if p["group"] != policyGroup && !(p["group"] == "" && p["kind"] == "Service") {
			return false
		}
	}
	return len(refs) > 0
}

func (s Store) keep(o *unstructured.Unstructured, wizard types.UID) bool {
	a, l := o.GetAnnotations(), o.GetLabels()
	if l[ownerLabel] == access.Executor && a[namespaceKey] == string(s.UID) && a[access.Installation] == string(s.Installation) && len(o.GetOwnerReferences()) == 0 {
		return true
	}
	if s.Namespace == "os-mesh" && l["app.kubernetes.io/managed-by"] == "Helm" && a["meta.helm.sh/release-name"] == "linkerd" && a["meta.helm.sh/release-namespace"] == s.Namespace {
		return true
	}
	if strings.HasPrefix(s.Namespace, "user-space-") && l["app.kubernetes.io/managed-by"] == access.Executor && (o.GetName() == "wizard-entry" || o.GetName() == "wizard-entry-index") {
		refs := o.GetOwnerReferences()
		return len(refs) == 1 && refs[0].APIVersion == "apps/v1" && refs[0].Kind == "Deployment" && refs[0].Name == "wizard" && wizard != "" && refs[0].UID == wizard
	}
	return false
}

// PruneLegacy runs only after a complete plan has been compiled. Never adopt
// a policy by name, copy grants from it, or remove someone else's finalizer.
func (s Store) PruneLegacy(ctx context.Context) error {
	if s.UID == "" || s.Installation == "" || s.Namespace == "" || s.Check == nil {
		return fmt.Errorf("missing mesh enrollment")
	}
	if err := s.Check(ctx); err != nil {
		return err
	}
	// Wizard policies are owned by a particular deployment generation. A
	// same-name replacement must not inherit its grants.
	var wizard types.UID
	if strings.HasPrefix(s.Namespace, "user-space-") {
		deployments := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
		live, err := s.Client.Resource(deployments).Namespace(s.Namespace).Get(ctx, "wizard", meta.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		if err == nil && live.GetDeletionTimestamp() == nil {
			wizard = live.GetUID()
		}
	}
	type removal struct {
		kind       schema.GroupVersionResource
		name       string
		uid        types.UID
		version    string
		finalizing bool
	}
	restore := false
	var stale []removal
	var outbound []*unstructured.Unstructured
	for _, gvr := range takeoverResources {
		api := s.Client.Resource(gvr).Namespace(s.Namespace)
		list, err := api.List(ctx, meta.ListOptions{})
		if err != nil {
			return fmt.Errorf("list %s in %s: %w", gvr.Resource, s.Namespace, err)
		}
		if list.GetResourceVersion() == "" || list.GetContinue() != "" || list.GetRemainingItemCount() != nil && *list.GetRemainingItemCount() != 0 {
			return fmt.Errorf("partial mesh inventory for %s", gvr.Resource)
		}
		for i := range list.Items {
			obj := &list.Items[i]
			// The last declaration may have disappeared while there was no leader.
			// Reuse the existing startup inventory, excluding retained deny servers.
			if (gvr != resources["Server"] || obj.GetAnnotations()[entryServer] == "true") && gvr != egressNetworks && obj.GetLabels()[ownerLabel] == access.Executor && s.keep(obj, wizard) {
				restore = true
			}
			if gvr.Group == gatewayGroup && !meshRoute(obj) || s.keep(obj, wizard) {
				continue
			}
			uid, rv := obj.GetUID(), obj.GetResourceVersion()
			if obj.GetNamespace() != s.Namespace || uid == "" || rv == "" || obj.GetName() == "" || obj.GetDeletionTimestamp() != nil {
				return fmt.Errorf("incomplete or terminating %s in %s", gvr.Resource, s.Namespace)
			}
			if gvr == egressNetworks {
				// Preserve outbound policy and route references across takeover.
				outbound = append(outbound, obj)
				continue
			}
			stale = append(stale, removal{gvr, obj.GetName(), uid, rv, len(obj.GetFinalizers()) > 0})
		}
	}
	if restore && s.Restore != nil {
		if err := s.Restore(); err != nil {
			return err
		}
	}
	// An incomplete inventory must never trigger even a partial cleanup.
	for _, o := range outbound {
		if err := s.Check(ctx); err != nil {
			return err
		}
		o.SetOwnerReferences(nil)
		s.bind(o)
		api := s.Client.Resource(egressNetworks).Namespace(s.Namespace)
		if _, err := api.Update(ctx, o, meta.UpdateOptions{FieldValidation: meta.FieldValidationStrict}); err != nil {
			return err
		}
	}
	for _, r := range stale {
		if err := s.Check(ctx); err != nil {
			return err
		}
		api := s.Client.Resource(r.kind).Namespace(s.Namespace)
		if err := api.Delete(ctx, r.name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &r.uid, ResourceVersion: &r.version}}); err != nil {
			return err
		}
		if r.finalizing {
			return fmt.Errorf("waiting for %s/%s finalizers", r.kind.Resource, r.name)
		}
	}
	return s.Check(ctx)
}

// Resolve only a collision with a fully compiled object. Keep the listener
// in place throughout the handoff. Grants are deleted before re-creation.
func (s Store) replaceLegacy(ctx context.Context, next *unstructured.Unstructured) error {
	api := s.api(next.GetKind())
	old, err := api.Get(ctx, next.GetName(), meta.GetOptions{})
	if err != nil {
		return err
	}
	uid, rv := old.GetUID(), old.GetResourceVersion()
	if uid == "" || rv == "" || old.GetNamespace() != s.Namespace || old.GetDeletionTimestamp() != nil || s.keep(old, "") || old.GetKind() != next.GetKind() || old.GetKind() == "HTTPRoute" && !meshRoute(old) {
		return fmt.Errorf("unresolved mesh collision %s/%s", next.GetKind(), next.GetName())
	}
	if err = s.Check(ctx); err != nil {
		return err
	}
	if next.GetKind() == "Server" {
		if len(old.GetFinalizers()) != 0 {
			return fmt.Errorf("legacy listener has finalizers")
		}
		next.SetUID(uid)
		next.SetResourceVersion(rv)
		_, err = api.Update(ctx, next, meta.UpdateOptions{FieldValidation: meta.FieldValidationStrict})
		return err
	}
	return api.Delete(ctx, old.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
}
