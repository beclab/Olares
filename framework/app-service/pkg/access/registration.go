package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy"
	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const capabilitiesAnnotation = "access.olares.io/provider-capabilities"
const catalogAnnotation = "access.olares.io/catalog-uid"

type ProviderDeclaration struct {
	ID, Service string
	Port        int32
	Rules       []HTTPRule
}

type CapabilityRequest struct{ AppName, Namespace, Capability string }

func installedApp(ctx context.Context, c client.Reader, namespace, name string) (*unstructured.Unstructured, error) {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(schema.GroupVersionKind{Group: "app.bytetrade.io", Version: "v1alpha1", Kind: "Application"})
	if err := c.Get(ctx, client.ObjectKey{Name: appv1.AppResourceName(name, namespace)}, u); err != nil {
		return nil, err
	}
	if u.GetUID() == "" || u.GetDeletionTimestamp() != nil || value(u.Object, "spec", "namespace") != namespace || value(u.Object, "spec", "name") != name {
		return nil, fmt.Errorf("application no longer identifies installed release %s/%s", namespace, name)
	}
	return u, nil
}

func reviewedCatalog(ctx context.Context, c client.Reader, appID, version, digest string) (*unstructured.Unstructured, error) {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(accessGVK("AppCapabilitySetList"))
	if err := c.List(ctx, &list, client.InNamespace(PolicyNamespace)); err != nil {
		return nil, err
	}
	var match *unstructured.Unstructured
	for i := range list.Items {
		u := &list.Items[i]
		r := objectMap(u.Object, "spec", "release")
		if u.GetDeletionTimestamp() != nil || u.GetUID() == "" || !validRelease(r) || value(u.Object, "spec", "reviewRef") == "" ||
			value(r, "applicationId") != appID || value(r, "version") != version || value(r, "artifactDigest") != digest {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("ambiguous reviewed catalog for release %s %s", appID, version)
		}
		match = u
	}
	if match == nil {
		return nil, fmt.Errorf("no reviewed catalog for installed artifact %s %s", appID, version)
	}
	return match, nil
}

// RegisterRelease binds the installed instance to a reviewed artifact. Registering
// a provider creates no allow policy. Only reviewed and approved bindings can
// be projected by the policy coordinator.
func RegisterRelease(ctx context.Context, c client.Client, namespace, name, owner, appID, version, digest string, declarations []ProviderDeclaration, requests []CapabilityRequest) error {
	app, err := installedApp(ctx, c, namespace, name)
	if err != nil {
		return err
	}
	if owner == "" || value(app.Object, "spec", "owner") != owner || value(app.Object, "spec", "appid") != appID {
		return fmt.Errorf("installed application owner or ID differs")
	}
	catalog, err := reviewedCatalog(ctx, c, appID, version, digest)
	if err != nil {
		return err
	}
	var ids []string
	for _, d := range declarations {
		if slices.Contains(ids, d.ID) {
			return fmt.Errorf("duplicate provider capability %s", d.ID)
		}
		ids = append(ids, d.ID)
		cap, err := selectCapability(catalog.Object, d.ID)
		if err != nil {
			return err
		}
		if value(cap, "protocol") != "HTTP" || value(cap, "serviceKey") != d.Service || value(cap, "enforcement") == "DedicatedPort" {
			return fmt.Errorf("provider %s differs from reviewed HTTP receiver", d.ID)
		}
		rules := readRules(cap, "rules")
		if err := ValidateHTTPRules(d.Rules); err != nil {
			return err
		}
		normalized := func(rules []HTTPRule) map[HTTPRule]bool {
			m := map[HTTPRule]bool{}
			for _, r := range rules {
				if r.PathType == "" {
					r.PathType = PathTypeExact
				}
				m[r] = true
			}
			return m
		}
		if !maps.Equal(normalized(d.Rules), normalized(rules)) {
			return fmt.Errorf("provider %s differs from reviewed HTTP rules", d.ID)
		}
		var svc corev1.Service
		if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: d.Service}, &svc); err != nil {
			return err
		}
		port := value(cap, "portName")
		if svc.DeletionTimestamp != nil || svc.Spec.Type == corev1.ServiceTypeExternalName || len(svc.Spec.Selector) == 0 || !slices.ContainsFunc(svc.Spec.Ports, func(p corev1.ServicePort) bool {
			return p.Port == d.Port && p.Name == port && p.Protocol == corev1.ProtocolTCP
		}) {
			return fmt.Errorf("provider %s has no matching TCP service port", d.ID)
		}
	}
	if len(ids) > 0 {
		if err := enrollProviderNamespace(ctx, c, namespace, app); err != nil {
			return err
		}
	}
	annotations := app.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	original := app.DeepCopy()
	slices.Sort(ids)
	annotations[capabilitiesAnnotation] = strings.Join(ids, ",")
	annotations[catalogAnnotation] = string(catalog.GetUID())
	annotations["access.olares.io/artifact-digest"] = digest
	annotations["access.olares.io/release-version"] = version
	annotations["access.olares.io/publisher-id"] = value(catalog.Object, "spec", "release", "publisherId")
	app.SetAnnotations(annotations)
	if !maps.Equal(original.GetAnnotations(), annotations) {
		if err := c.Patch(ctx, app, client.MergeFromWithOptions(original, client.MergeFromWithOptimisticLock{})); err != nil {
			return err
		}
	}
	for _, request := range requests {
		if err := requestCapability(ctx, c, app, catalog, request); err != nil {
			return err
		}
	}
	return nil
}

// Delegate projection in this provider namespace only after verifying its
// installed UID, reviewed catalog and Service. The binding dies with the app.
func enrollProviderNamespace(ctx context.Context, c client.Client, ns string, app *unstructured.Unstructured) error {
	const role = "olares-access-projection-writer"
	want := &rbac.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("olares-provider-%x", sha256.Sum256([]byte(app.GetUID())))[:48], Namespace: ns,
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(app, app.GroupVersionKind())}},
		RoleRef:  rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: role},
		Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: "kube-system", Name: networkpolicy.Owner}},
	}
	var existing rbac.RoleBinding
	err := c.Get(ctx, client.ObjectKeyFromObject(want), &existing)
	if apierrors.IsNotFound(err) {
		return c.Create(ctx, want)
	}
	if err != nil {
		return err
	}
	if existing.DeletionTimestamp != nil || !metav1.IsControlledBy(&existing, app) ||
		existing.RoleRef != want.RoleRef || !slices.Equal(existing.Subjects, want.Subjects) {
		return fmt.Errorf("invalid policy writer delegation in %s", ns)
	}
	return nil
}

func requestCapability(ctx context.Context, c client.Client, app, catalog *unstructured.Unstructured, request CapabilityRequest) error {
	target, err := installedApp(ctx, c, request.Namespace, request.AppName)
	if err != nil {
		return err
	}
	owner := value(app.Object, "spec", "owner")
	if target.GetUID() == app.GetUID() {
		return fmt.Errorf("source and target are the same instance")
	}
	profile := map[string]any{"ownership": "User", "workloadClass": "Application", "ownerUserId": owner}
	targetProfile := profile
	relation := "SameUser"
	system, _, _ := unstructured.NestedBool(target.Object, "spec", "isSysApp")
	switch {
	case system && platformNamespace(request.Namespace):
		targetProfile = map[string]any{"ownership": "Platform", "workloadClass": "System"}
		relation = "PlatformCapability"
	case sharedApplication(target):
		targetProfile = map[string]any{"ownership": "Shared", "workloadClass": "Application"}
		relation = "SharedCapability"
	case owner != value(target.Object, "spec", "owner"):
		return fmt.Errorf("requested provider belongs to another tenant")
	}
	ann := target.GetAnnotations()
	tc, err := reviewedCatalog(ctx, c, value(target.Object, "spec", "appid"), ann["access.olares.io/release-version"], ann["access.olares.io/artifact-digest"])
	if err != nil {
		return err
	}
	if ann[catalogAnnotation] != string(tc.GetUID()) || ann["access.olares.io/publisher-id"] != value(tc.Object, "spec", "release", "publisherId") {
		return fmt.Errorf("target provider registration has changed")
	}
	if !slices.Contains(strings.Split(ann[capabilitiesAnnotation], ","), request.Capability) {
		return fmt.Errorf("capability %s is not registered at this instance", request.Capability)
	}
	if _, err := selectCapability(tc.Object, request.Capability); err != nil {
		return err
	}
	var ns corev1.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: request.Namespace}, &ns); err != nil {
		return err
	}
	if ns.UID == "" || ns.DeletionTimestamp != nil {
		return fmt.Errorf("target namespace is unavailable")
	}

	spec := map[string]any{"installTransactionId": string(app.GetUID()), "requesterUserId": owner, "sourceRelease": objectMap(catalog.Object, "spec", "release"),
		"accessScope": map[string]any{"sourceProfile": profile, "targetProfile": targetProfile, "relation": relation, "delivery": "Direct", "userContext": "WorkloadOnly"},
		"target":      map[string]any{"instanceRef": instanceRef(target), "namespaceRef": instanceRef(&ns), "capabilitySetRef": instanceRef(tc), "capabilityId": request.Capability},
		"purpose":     "Installed application requests provider " + request.Capability, "required": true}
	encoded, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(encoded))
	spec["requestDigest"] = "sha256:" + sum
	spec["expiresAt"] = time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	u := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	u.SetGroupVersionKind(accessGVK("AppAccessRequest"))
	u.SetNamespace(PolicyNamespace)
	u.SetName("install-" + sum[:48])
	u.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: app.GetAPIVersion(), Kind: "Application", Name: app.GetName(), UID: app.GetUID(), Controller: ptr.To(true)}})
	err = c.Create(ctx, u)
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(u.GroupVersionKind())
	if err = c.Get(ctx, client.ObjectKeyFromObject(u), existing); err != nil {
		return err
	}
	oldSpec := objectMap(existing.Object, "spec")
	delete(oldSpec, "expiresAt")
	delete(oldSpec, "requestDigest")
	oldIntent, err := json.Marshal(oldSpec)
	if err != nil {
		return err
	}
	if string(oldIntent) != string(encoded) || value(existing.Object, "spec", "requestDigest") != "sha256:"+sum || !slices.EqualFunc(existing.GetOwnerReferences(), u.GetOwnerReferences(), func(a, b metav1.OwnerReference) bool {
		return a.UID == b.UID && a.Name == b.Name && a.Kind == b.Kind && a.APIVersion == b.APIVersion && ptr.Deref(a.Controller, false) == ptr.Deref(b.Controller, false)
	}) || existing.GetDeletionTimestamp() != nil {
		return fmt.Errorf("existing provider request differs from the install intent")
	}
	return nil
}

// RevokeRelease removes the registration, withdraws immutable grants on both
// sides of the binding, and waits for their actual receiver permissions to go.
func RevokeRelease(ctx context.Context, c client.Client, namespace, name, owner string) (bool, error) {
	app, err := installedApp(ctx, c, namespace, name)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if value(app.Object, "spec", "owner") != owner {
		return false, fmt.Errorf("refusing to revoke another owner's instance")
	}
	return withdrawInstance(ctx, c, app, namespace)
}

// PrepareReleaseUpgrade waits for grants bound to the prior artifact to be
// withdrawn before replacing its workloads. Retrying the identical registered
// artifact keeps its approval. Missing registrations can still have pending
// projections from an interrupted withdrawal.
func PrepareReleaseUpgrade(ctx context.Context, c client.Client, namespace, name, owner, appID, version, digest string) (bool, error) {
	app, err := installedApp(ctx, c, namespace, name)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if owner == "" || value(app.Object, "spec", "owner") != owner || value(app.Object, "spec", "appid") != appID {
		return false, fmt.Errorf("refusing to upgrade a different application instance")
	}
	ann := app.GetAnnotations()
	if ann[catalogAnnotation] != "" && digest != "" && ann["access.olares.io/artifact-digest"] == digest && ann["access.olares.io/release-version"] == version {
		return true, nil
	}
	return withdrawInstance(ctx, c, app, namespace)
}

func withdrawInstance(ctx context.Context, c client.Client, app *unstructured.Unstructured, namespace string) (bool, error) {
	if ann := app.GetAnnotations(); ann[catalogAnnotation] != "" {
		before := app.DeepCopy()
		for _, key := range []string{catalogAnnotation, capabilitiesAnnotation, "access.olares.io/artifact-digest", "access.olares.io/release-version", "access.olares.io/publisher-id"} {
			delete(ann, key)
		}
		app.SetAnnotations(ann)
		if err := c.Patch(ctx, app, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return false, err
		}
	}
	var requests unstructured.UnstructuredList
	requests.SetGroupVersionKind(accessGVK("AppAccessRequestList"))
	if err := c.List(ctx, &requests, client.InNamespace(PolicyNamespace)); err != nil {
		return false, err
	}
	for i := range requests.Items {
		req := &requests.Items[i]
		if !strings.HasPrefix(req.GetName(), "install-") || value(req.Object, "status", "decision", "outcome") != "" {
			continue
		}
		source := value(req.Object, "spec", "installTransactionId") == string(app.GetUID()) && metav1.IsControlledBy(req, app)
		target := bindingRef(req.Object, "spec", "target", "instanceRef") == (objectBinding{app.GetName(), string(app.GetUID())})
		if source || target {
			uid, rv := req.GetUID(), req.GetResourceVersion()
			if err := c.Delete(ctx, req, client.Preconditions{UID: &uid, ResourceVersion: &rv}); client.IgnoreNotFound(err) != nil {
				return false, err
			}
		}
	}
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(accessGVK("AppAccessPolicyList"))
	if err := c.List(ctx, &list, client.InNamespace(PolicyNamespace)); err != nil {
		return false, err
	}
	complete := true
	for i := range list.Items {
		u := &list.Items[i]
		match := func(side string) bool {
			return bindingRef(u.Object, "spec", "binding", side, "instanceRef") == (objectBinding{app.GetName(), string(app.GetUID())}) && value(u.Object, "spec", "binding", side, "namespaceRef", "name") == namespace
		}
		if !match("source") && !match("target") {
			continue
		}
		b, err := readBinding(u)
		if err != nil {
			return false, err
		}
		if b.policy.DesiredState != DesiredRevoked {
			before := u.DeepCopy()
			if err := unstructured.SetNestedField(u.Object, DesiredRevoked, "spec", "desiredState"); err != nil {
				return false, err
			}
			if err := c.Patch(ctx, u, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
				return false, err
			}
		}
		if !withdrawalConfirmed(u) {
			complete = false
		}
	}
	return complete, nil
}

// ManifestProviderRules supports explicit methods and literal paths. A wildcard
// in a legacy non-resource URL has different semantics from a Linkerd path.
func ManifestProviderRules(methods, paths []string) ([]HTTPRule, error) {
	var rules []HTTPRule
	for _, method := range methods {
		method = strings.ToUpper(method)
		if !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, method) {
			return nil, fmt.Errorf("unsupported provider method %q", method)
		}
		for _, path := range paths {
			pathType := PathTypeExact
			if strings.ContainsAny(path, "*?#") {
				return nil, fmt.Errorf("provider path %q requires an explicit reviewed route", path)
			}
			rules = append(rules, HTTPRule{Method: method, Path: path, PathType: pathType})
		}
	}
	return rules, ValidateHTTPRules(rules)
}
