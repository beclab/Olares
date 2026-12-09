package access

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const bindingFinalizer = "access.olares.io/revoke-projection"

// ReconcileAccessPolicy resolves a persisted grant and withdraws existing permissions
// when any bound object is replaced, removed, or no longer matches approval.
func ReconcileAccessPolicy(ctx context.Context, c client.Client, u *unstructured.Unstructured, enabled bool) error {
	if !enabled {
		return nil
	}
	b, err := readBinding(u)
	if err != nil {
		return err
	}
	deleting := !u.GetDeletionTimestamp().IsZero()
	if deleting || b.policy.DesiredState == DesiredRevoked {
		if err := b.withdraw(ctx, c); err != nil {
			return err
		}
		if err := b.confirmWithdrawal(ctx, c, u); err != nil {
			return err
		}
		if deleting && controllerutil.ContainsFinalizer(u, bindingFinalizer) {
			original := u.DeepCopy()
			controllerutil.RemoveFinalizer(u, bindingFinalizer)
			return c.Patch(ctx, u, client.MergeFromWithOptions(original, client.MergeFromWithOptimisticLock{}))
		}
		return nil
	}
	if err := b.resolve(ctx, c); err != nil {
		return errors.Join(err, b.withdraw(ctx, c))
	}
	if !controllerutil.ContainsFinalizer(u, bindingFinalizer) {
		original := u.DeepCopy()
		controllerutil.AddFinalizer(u, bindingFinalizer)
		return c.Patch(ctx, u, client.MergeFromWithOptions(original, client.MergeFromWithOptimisticLock{}))
	}
	if b.policy.RouteMode == RouteModeViaAppGateway {
		return b.reconcileGateway(ctx, c)
	}
	if err := b.checkTarget(ctx, c); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	objects, err := activeLinkerd(b.policy)
	if err != nil {
		return err
	}
	if err := applyProjections(ctx, c, []DesiredObject{objects.server, objects.identity, objects.route}); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	if ok, err := routeReady(ctx, c, objects.route, "policy.linkerd.io", "Server", b.policy.Namespace, objects.server.Name, ""); err != nil || !ok {
		return errors.Join(err, fmt.Errorf("target route is not accepted for its current generation"), b.withdrawAllows(ctx, c))
	}
	if err := b.stillActive(ctx, c); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	if err := applyProjections(ctx, c, []DesiredObject{objects.authorization}); err != nil {
		return errors.Join(err, b.withdrawAllows(ctx, c))
	}
	return nil
}

// A revoke receipt refers to the current immutable grant and generation. Only
// the projection writer may publish it after reading both enforcement APIs.
func withdrawalConfirmed(u *unstructured.Unstructured) bool {
	conditions, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	return value(u.Object, "spec", "desiredState") == DesiredRevoked && currentCondition(conditions, u.GetGeneration(), "Withdrawn")
}

func (b boundPolicy) confirmWithdrawal(ctx context.Context, c client.Client, u *unstructured.Unstructured) error {
	labels := client.MatchingLabels{ManagedByLabel: ManagedByAccessPolicy, PolicyNameLabel: projectionOwner(b.policy)}
	for _, kind := range []schema.GroupVersionKind{
		{Group: "policy.linkerd.io", Version: "v1alpha1", Kind: "AuthorizationPolicyList"},
		{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicyList"},
	} {
		var live unstructured.UnstructuredList
		live.SetGroupVersionKind(kind)
		if err := c.List(ctx, &live, labels); err != nil {
			return err
		}
		if len(live.Items) != 0 {
			return fmt.Errorf("grant %s still has %s projections", u.GetName(), kind.Kind)
		}
	}
	if u.GetDeletionTimestamp() != nil || withdrawalConfirmed(u) {
		return nil
	}
	conditions, _, err := unstructured.NestedSlice(u.Object, "status", "conditions")
	if err != nil {
		return err
	}
	filtered := conditions[:0]
	for _, item := range conditions {
		existing, _ := item.(map[string]any)
		if existing["type"] != "Withdrawn" {
			filtered = append(filtered, item)
		}
	}
	conditions = append(filtered, map[string]any{"type": "Withdrawn", "status": "True", "reason": "ProjectionsRemoved",
		"message": "Receiver permissions and transport grants have been withdrawn", "observedGeneration": u.GetGeneration(),
		"lastTransitionTime": time.Now().UTC().Format(time.RFC3339)})
	if u.Object["status"] == nil {
		u.Object["status"] = map[string]any{}
	}
	if err := unstructured.SetNestedSlice(u.Object, conditions, "status", "conditions"); err != nil {
		return err
	}
	return c.Status().Update(ctx, u)
}

func (b boundPolicy) withdraw(ctx context.Context, c client.Client) error {
	b.policy.DesiredState = DesiredRevoked
	if b.policy.RouteMode == RouteModeViaAppGateway {
		return b.withdrawGateway(ctx, c)
	}
	return reconcileProjectedPolicy(ctx, c, b.policy)
}

func reconcileProjectedPolicy(ctx context.Context, c client.Client, p PolicySpec) error {
	plan, err := CompilePolicy(p, true)
	if err != nil {
		return err
	}
	desired, err := BuildLinkerdObjects(plan, p)
	if err != nil {
		return err
	}
	return applyProjections(ctx, c, desired)
}

func applyProjections(ctx context.Context, c client.Client, desired []DesiredObject) error {
	for _, d := range desired {
		if err := ctx.Err(); err != nil {
			return err
		}
		existing := &unstructured.Unstructured{}
		existing.SetGroupVersionKind(d.GVK)
		err := c.Get(ctx, types.NamespacedName{Namespace: d.Namespace, Name: d.Name}, existing)
		switch {
		case apierrors.IsNotFound(err):
			if !d.Delete {
				if err := c.Create(ctx, d.Object); err != nil {
					return err
				}
			}
			continue
		case err != nil:
			return err
		}
		labels := existing.GetLabels()
		if labels[ManagedByLabel] != ManagedByAccessPolicy || labels[PolicyNameLabel] != d.Object.GetLabels()[PolicyNameLabel] ||
			(d.GVK.Kind == "NetworkPolicy" && labels[security.RouteControlComponentLabel] != security.AccessTransportComponentValue) {
			return fmt.Errorf("refusing to change %s %s/%s owned by another controller", d.GVK.Kind, d.Namespace, d.Name)
		}
		if d.Delete {
			uid, rv := existing.GetUID(), existing.GetResourceVersion()
			if err := c.Delete(ctx, existing, client.Preconditions{UID: &uid, ResourceVersion: &rv}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
			continue
		}
		if reflect.DeepEqual(existing.Object["spec"], d.Object.Object["spec"]) {
			continue
		}
		existing.Object["spec"] = d.Object.Object["spec"]
		if err := c.Update(ctx, existing); err != nil {
			return err
		}
	}
	return nil
}
