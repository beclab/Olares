package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const sameTenantDefault = "SameTenantDefault"

func sameTenantRequest(spec map[string]any) bool {
	rule := rules.AutomaticApproval()
	owner := value(spec, "requesterUserId")
	scope := objectMap(spec, "accessScope")
	if !rule.Enabled || owner == "" || value(scope, "relation") != rule.Relation || value(spec, "requestDigest") == "" || value(spec, "installTransactionId") == "" || !validRelease(objectMap(spec, "sourceRelease")) {
		return false
	}
	for _, side := range []string{"sourceProfile", "targetProfile"} {
		if value(scope, side, "ownerUserId") != owner || value(scope, side, "ownership") != rule.Ownership || value(scope, side, "workloadClass") != rule.WorkloadClass {
			return false
		}
	}
	return true
}

func approvalDigest(req, binding map[string]any) (string, error) {
	snapshot := maps.Clone(binding)
	delete(snapshot, "defaultApprovalDigest")
	data, err := json.Marshal([]any{value(req, "metadata", "uid"), objectMap(req, "spec"), snapshot})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data)), nil
}

func checkDefaultDecision(req, binding map[string]any) error {
	spec, decision := objectMap(req, "spec"), objectMap(req, "status", "decision")
	uid := value(req, "metadata", "uid")
	if !sameTenantRequest(spec) || uid == "" || value(decision, "approvalMode") != sameTenantDefault || value(decision, "outcome") != "Approved" || value(decision, "actorUserId") != "" || value(decision, "receiptId") != "request-"+uid || objectMap(binding, "consent") != nil {
		return fmt.Errorf("request has no matching default approval")
	}
	if !reflect.DeepEqual(objectMap(binding, "accessScope"), objectMap(spec, "accessScope")) ||
		!reflect.DeepEqual(objectMap(binding, "source", "release"), objectMap(spec, "sourceRelease")) ||
		value(binding, "source", "requestDigest") != value(spec, "requestDigest") ||
		bindingRef(binding, "requestRef") != (objectBinding{Name: value(req, "metadata", "name"), UID: uid}) {
		return fmt.Errorf("default grant does not match the installation request")
	}
	target := objectMap(spec, "target")
	for _, field := range []string{"instanceRef", "namespaceRef", "capabilitySetRef"} {
		if bindingRef(binding, "target", field) != bindingRef(target, field) {
			return fmt.Errorf("default grant target %s changed", field)
		}
	}
	if value(binding, "target", "capabilityId") != value(target, "capabilityId") {
		return fmt.Errorf("default grant capability changed")
	}
	d, err := approvalDigest(req, binding)
	if err != nil || value(binding, "defaultApprovalDigest") != d || value(decision, "intentDigest") != d {
		return fmt.Errorf("default approval changed since decision")
	}
	at, err := time.Parse(time.RFC3339Nano, value(decision, "decidedAt"))
	deadline, expiryErr := time.Parse(time.RFC3339Nano, value(spec, "expiresAt"))
	if err != nil || expiryErr != nil || !at.Before(deadline) {
		return fmt.Errorf("invalid default approval deadline")
	}
	return nil
}

var installedAppGVK = schema.GroupVersionKind{Group: "app.bytetrade.io", Version: "v1alpha1", Kind: "Application"}

// The source release in the trusted installation request predates workload creation.
// Resolve one installed instance. Clones with indistinguishable releases require review.
func sourceInstance(ctx context.Context, c client.Client, spec map[string]any) (*unstructured.Unstructured, error) {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(installedAppGVK.GroupVersion().WithKind("ApplicationList"))
	if err := c.List(ctx, &list); err != nil {
		return nil, err
	}
	var found *unstructured.Unstructured
	rel := objectMap(spec, "sourceRelease")
	for i := range list.Items {
		o := &list.Items[i]
		if o.GetDeletionTimestamp() != nil || value(o.Object, "spec", "owner") != value(spec, "requesterUserId") || !matchesInstalledRelease(o, rel) {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("source release has multiple installed instances")
		}
		found = o
	}
	if found == nil {
		return nil, fmt.Errorf("reviewed source instance is not installed")
	}
	return found, nil
}

func privateNamespace(app *unstructured.Unstructured, ns *core.Namespace) error {
	name, owner := value(app.Object, "spec", "name"), value(app.Object, "spec", "owner")
	internal, _ := security.IsUserInternalNamespaces(ns.Name)
	if name == "" || owner == "" || internal || strings.HasPrefix(ns.Name, "os-") || security.IsUnderLayerNamespace(ns.Name) || ns.UID == "" || ns.DeletionTimestamp != nil || ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue || ns.Labels[security.NamespaceSharedLabel] == "true" {
		return fmt.Errorf("expected a private application namespace")
	}
	if boundOwner := ns.Labels[security.NamespaceOwnerLabel]; boundOwner != "" && boundOwner != owner {
		return fmt.Errorf("namespace tenant changed")
	}
	labels := ns.Labels
	if (labels[constants.ApplicationNameLabel] != "" && labels[constants.ApplicationNameLabel] != name) || (labels[constants.ApplicationInstallUserLabel] != "" && labels[constants.ApplicationInstallUserLabel] != owner) || (ns.Name != name+"-"+owner && (labels[constants.ApplicationNameLabel] != name || labels[constants.ApplicationInstallUserLabel] != owner)) {
		return fmt.Errorf("namespace does not belong to the requested application")
	}
	return nil
}

func defaultBinding(ctx context.Context, c client.Client, req *unstructured.Unstructured) (map[string]any, error) {
	spec := objectMap(req.Object, "spec")
	targetRef := objectMap(spec, "target")
	capset, err := boundObject(ctx, c, PolicyNamespace, accessGVK("AppCapabilitySet"), bindingRef(targetRef, "capabilitySetRef"))
	if err != nil {
		return nil, err
	}
	cap, err := selectCapability(capset.Object, value(targetRef, "capabilityId"))
	if err != nil {
		return nil, err
	}
	if slices.Contains(rules.AutomaticApproval().RequirePlatformReview, value(cap, "approval")) {
		return nil, nil
	}
	targetApp, err := boundObject(ctx, c, "", installedAppGVK, bindingRef(targetRef, "instanceRef"))
	if err != nil {
		return nil, err
	}
	target, workload, err := instanceWorkload(ctx, c, targetApp, true)
	if err != nil {
		return nil, err
	}
	if bindingRef(target, "namespaceRef") != bindingRef(targetRef, "namespaceRef") {
		return nil, fmt.Errorf("requested target namespace changed")
	}
	target["capabilitySetRef"] = targetRef["capabilitySetRef"]
	target["capabilityId"] = targetRef["capabilityId"]
	target["service"], err = installedServicePort(ctx, c, bindingRef(target, "namespaceRef").Name, cap, workload)
	if err != nil {
		return nil, err
	}
	app, err := sourceInstance(ctx, c, spec)
	if err != nil {
		return nil, err
	}
	source, _, err := instanceWorkload(ctx, c, app, true)
	if err != nil {
		return nil, err
	}
	source["release"] = spec["sourceRelease"]
	source["requestDigest"] = spec["requestDigest"]
	scope := objectMap(spec, "accessScope")
	b := boundPolicy{policy: PolicySpec{Namespace: bindingRef(target, "namespaceRef").Name}, source: source, target: target, scope: scope}
	if err := b.resolveEndpoints(ctx, c, req); err != nil {
		return nil, err
	}
	return map[string]any{"source": source, "target": target, "accessScope": scope, "requestRef": instanceRef(req)}, nil
}

// After a crash the recorded decision may exist before the grant. Only an exact
// replay can finish publication. A present grant, including Revoked, is terminal.
func reconcileDefaultRequest(ctx context.Context, c client.Client, req *unstructured.Unstructured) error {
	spec := objectMap(req.Object, "spec")
	decision := objectMap(req.Object, "status", "decision")
	if req.GetNamespace() != PolicyNamespace || req.GetUID() == "" || req.GetDeletionTimestamp() != nil || !sameTenantRequest(spec) || decision != nil && value(decision, "approvalMode") != sameTenantDefault {
		return nil
	}
	expires, err := time.Parse(time.RFC3339Nano, value(spec, "expiresAt"))
	if err != nil {
		return err
	}
	if decision == nil && !time.Now().Before(expires) {
		return nil
	}
	grant := &unstructured.Unstructured{}
	grant.SetGroupVersionKind(accessGVK("AppAccessPolicy"))
	grant.SetNamespace(PolicyNamespace)
	grant.SetName("request-" + string(req.GetUID()))
	if err := c.Get(ctx, client.ObjectKeyFromObject(grant), grant); !apierrors.IsNotFound(err) {
		return err
	}
	binding, err := defaultBinding(ctx, c, req)
	if err != nil || binding == nil {
		return err
	}
	digest, err := approvalDigest(req.Object, binding)
	if err != nil {
		return err
	}
	binding["defaultApprovalDigest"] = digest
	if decision == nil {
		// Resolution may span multiple API reads. Fence publication against a
		// human decision or replacement recorded while the endpoints were resolved.
		live, err := boundObject(ctx, c, PolicyNamespace, accessGVK("AppAccessRequest"), objectBinding{req.GetName(), string(req.GetUID())})
		if err != nil {
			return err
		}
		if live.GetResourceVersion() != req.GetResourceVersion() || objectMap(live.Object, "status", "decision") != nil {
			return apierrors.NewConflict(schema.GroupResource{Group: "access.olares.io", Resource: "appaccessrequests"}, req.GetName(), fmt.Errorf("request changed during approval"))
		}
		now := time.Now()
		if !now.Before(expires) {
			return nil
		}
		req = req.DeepCopy()
		decision = map[string]any{"approvalMode": sameTenantDefault, "outcome": "Approved", "receiptId": grant.GetName(), "intentDigest": digest, "decidedAt": now.UTC().Format(time.RFC3339Nano)}
		if err := unstructured.SetNestedMap(req.Object, decision, "status", "decision"); err != nil {
			return err
		}
		if err := c.Status().Update(ctx, req); err != nil {
			return err
		}
	}
	if err := checkDefaultDecision(req.Object, binding); err != nil {
		return err
	}
	grant.Object["spec"] = map[string]any{"desiredState": "Active", "binding": binding}
	if err := c.Create(ctx, grant); !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

func SyncDefaultApprovals(ctx context.Context, c client.Client) error {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(accessGVK("AppAccessRequestList"))
	if err := c.List(ctx, &list, client.InNamespace(PolicyNamespace)); err != nil {
		if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	var result error
	for i := range list.Items {
		req := &list.Items[i]
		if err := reconcileDefaultRequest(ctx, c, req); err != nil {
			result = errors.Join(result, fmt.Errorf("request %s: %w", req.GetName(), err))
		}
	}
	return result
}
