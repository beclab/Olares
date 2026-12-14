package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/users/activeusers"
	iam "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (r *NetworkPolicyReconciler) reconcileAuthEnrollment(ctx context.Context, reader client.Reader) error {
	var cm corev1.ConfigMap
	if err := reader.Get(ctx, client.ObjectKey{Namespace: frameworkmesh.Namespace, Name: frameworkmesh.AuthEnrollmentName}, &cm); err != nil {
		return client.IgnoreNotFound(err)
	}
	if cm.Labels[catalog.OwnerLabel] != catalog.Owner || cm.Immutable == nil || !*cm.Immutable || cm.DeletionTimestamp != nil || len(cm.OwnerReferences) != 0 {
		return fmt.Errorf("unexpected owner or mutable Auth enrollment")
	}
	var scope frameworkmesh.LegacyAuth
	if err := json.Unmarshal([]byte(cm.Data["enrollment"]), &scope); err != nil {
		return err
	}
	if !scope.Enforce {
		return fmt.Errorf("strict Auth enrollment requires a deny listener")
	}
	wanted, err := scope.Objects()
	if err != nil {
		return err
	}
	for i := range wanted {
		if err := reconcilePolicyObject(ctx, r.DynamicClient, "auth-backend", &wanted[i], nil, false, nil); err != nil {
			return err
		}
	}
	return nil
}

// Keep the live UID throughout adoption. Helm reads the keep annotation from
// the API server before deleting resources omitted by the next chart revision.
func reconcilePolicyObject(ctx context.Context, dc dynamic.Interface, scope string, desired, current *unstructured.Unstructured, listed bool, tenantUIDs map[string]string) error {
	gvr, err := frameworkmesh.Resource(desired.GetKind())
	if err != nil {
		return err
	}
	api := dc.Resource(gvr).Namespace(desired.GetNamespace())
	if !listed {
		current, err = api.Get(ctx, desired.GetName(), meta.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	labels := map[string]string{catalog.OwnerLabel: catalog.Owner, frameworkmesh.MigratedLabel: scope}
	if current == nil || apierrors.IsNotFound(err) {
		desired.SetLabels(labels)
		desired.SetAnnotations(map[string]string{"helm.sh/resource-policy": "keep"})
		_, err = api.Create(ctx, desired, meta.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	ann := current.GetAnnotations()
	owned := current.GetLabels()[catalog.OwnerLabel] == catalog.Owner && current.GetLabels()[frameworkmesh.MigratedLabel] == scope
	legacy := current.GetLabels()[catalog.OwnerLabel] == "Helm" && ann["meta.helm.sh/release-name"] == desired.GetNamespace() && ann["meta.helm.sh/release-namespace"] == desired.GetNamespace()
	tenantOwned := scope == frameworkmesh.FrameworkRecord && transferableMarketGrant(current, tenantUIDs)
	if (!owned && !legacy && !tenantOwned) || current.GetDeletionTimestamp() != nil || len(current.GetOwnerReferences()) != 0 && !tenantOwned {
		return fmt.Errorf("unexpected owner of %s %s/%s", desired.GetKind(), desired.GetNamespace(), desired.GetName())
	}
	if (legacy || tenantOwned) && !frameworkPolicySpecMatches(desired, current) {
		return fmt.Errorf("policy %s changed during ownership transfer", desired.GetName())
	}
	if owned && ann["helm.sh/resource-policy"] == "keep" && frameworkPolicySpecMatches(desired, current) {
		return nil
	}
	updatedLabels := maps.Clone(current.GetLabels())
	maps.Copy(updatedLabels, labels)
	if tenantOwned {
		current.SetOwnerReferences(nil)
		delete(updatedLabels, marketTenantKey)
		delete(updatedLabels, security.RouteControlComponentLabel)
	}
	current.SetLabels(updatedLabels)
	if ann == nil {
		ann = map[string]string{}
	}
	ann["helm.sh/resource-policy"] = "keep"
	delete(ann, "meta.helm.sh/release-name")
	delete(ann, "meta.helm.sh/release-namespace")
	current.SetAnnotations(ann)
	if !frameworkPolicySpecMatches(desired, current) {
		current.Object["spec"] = desired.Object["spec"]
	}
	_, err = api.Update(ctx, current, meta.UpdateOptions{})
	return err
}

// Adopt only a known dynamic Market projection for the same IAM account.
func transferableMarketGrant(o *unstructured.Unstructured, tenantUIDs map[string]string) bool {
	tenant := o.GetLabels()[marketTenantKey]
	owner := meta.GetControllerOf(o)
	if tenant == "" || tenantUIDs[tenant] == "" || o.GetNamespace() != marketNamespace || o.GetLabels()[catalog.OwnerLabel] != security.RouteControlManagedByValue ||
		o.GetLabels()[security.RouteControlComponentLabel] != security.MarketTenantComponentValue || len(o.GetOwnerReferences()) != 1 ||
		owner == nil || owner.Kind != "User" || owner.APIVersion != iam.SchemeGroupVersion.String() || owner.Name != tenant || string(owner.UID) != tenantUIDs[tenant] ||
		o.GetAnnotations()["meta.helm.sh/release-name"] != "" || o.GetAnnotations()["meta.helm.sh/release-namespace"] != "" {
		return false
	}
	return slices.Contains([]string{"HTTPRoute", "AuthorizationPolicy", "MeshTLSAuthentication"}, o.GetKind()) &&
		slices.Contains([]string{"market-provider-" + tenant, "market-model-directory-" + tenant, "market-app-progress-" + tenant, "market-lifecycle-" + tenant, "market-runtime-" + tenant}, o.GetName())
}

func frameworkPolicySpecMatches(want, live *unstructured.Unstructured) bool {
	return apiequality.Semantic.DeepEqual(want.Object["spec"], live.Object["spec"])
}

// Reconcile named release scopes only after their installer has staged the
// inventory. On cold boot the namespaced Linkerd APIs can still be absent.
func (r *NetworkPolicyReconciler) reconcileReleaseMesh(ctx context.Context, reader client.Reader, namespace string) error {
	record := frameworkmesh.FrameworkRecord
	if namespace == "os-platform" {
		record = frameworkmesh.PlatformRecord
	}
	var cm corev1.ConfigMap
	if err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: record}, &cm); err != nil {
		return client.IgnoreNotFound(err)
	}
	if cm.Labels[catalog.OwnerLabel] != catalog.Owner || cm.Annotations["meta.helm.sh/release-name"] != "" || cm.DeletionTimestamp != nil || len(cm.OwnerReferences) != 0 {
		return fmt.Errorf("unexpected owner of policy inventory %s/%s", namespace, record)
	}
	var objects []unstructured.Unstructured
	var tenantUIDs map[string]string
	if namespace == "os-platform" {
		if phase := cm.Data["phase"]; phase != "prepare" && phase != "enabled" {
			return fmt.Errorf("invalid TAPR enrollment phase")
		}
		objects = frameworkmesh.TAPRObjects(r.RetireTenantProxy)
	} else {
		var desired frameworkmesh.Framework
		if err := json.Unmarshal([]byte(cm.Data["inventory"]), &desired); err != nil {
			return err
		}
		if desired.Phase != cm.Data["phase"] {
			return fmt.Errorf("inconsistent framework enrollment phase")
		}
		var err error
		objects, err = r.frameworkTenantPolicies(ctx, reader, &cm, desired)
		tenantUIDs = make(map[string]string, len(desired.Tenants))
		for _, t := range desired.Tenants {
			tenantUIDs[t.Name] = t.UserUID
		}
		if err != nil {
			return err
		}
	}
	return reconcileReleaseObjects(ctx, r.DynamicClient, namespace, record, objects, tenantUIDs)
}

func (r *NetworkPolicyReconciler) frameworkTenantPolicies(ctx context.Context, reader client.Reader, record *corev1.ConfigMap, desired frameworkmesh.Framework) ([]unstructured.Unstructured, error) {
	if err := desired.Validate(); err != nil {
		return nil, err
	}
	users := make(map[string]frameworkmesh.Principal, len(desired.Tenants))
	for _, tenant := range desired.Tenants {
		var user meta.PartialObjectMetadata
		user.SetGroupVersionKind(iam.SchemeGroupVersion.WithKind("User"))
		err := reader.Get(ctx, client.ObjectKey{Name: tenant.Name}, &user)
		if apierrors.IsNotFound(err) || apimeta.IsNoMatchError(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if user.DeletionTimestamp != nil {
			users[tenant.Name] = frameworkmesh.Principal{}
			continue
		}
		users[tenant.Name] = frameworkmesh.Principal{UID: string(user.UID), Role: user.Annotations["bytetrade.io/owner-role"]}
	}
	objects, err := desired.LiveObjects(users)
	if err != nil {
		return nil, err
	}
	if len(desired.Tenants) == 1 {
		t := &desired.Tenants[0]
		if u := users[t.Name]; t.UserUID == "" && u.UID != "" && u.Role == "owner" {
			t.UserUID = u.UID
			raw, err := json.Marshal(desired)
			if err != nil {
				return nil, err
			}
			pinned := record.DeepCopy()
			pinned.Data["inventory"] = string(raw)
			if _, err = r.KubeClient.CoreV1().ConfigMaps(record.Namespace).Update(ctx, pinned, meta.UpdateOptions{}); err != nil {
				return nil, err
			}
		}
	}
	if desired.DirectAuth {
		var spaces corev1.NamespaceList
		if err := reader.List(ctx, &spaces, client.MatchingLabels{security.NamespaceTypeLabel: security.UserSpace}); err != nil {
			return nil, err
		}
		for _, ns := range spaces.Items {
			tenant := ns.Labels[security.NamespaceOwnerLabel]
			if tenant == "" || ns.Name != "user-space-"+tenant || ns.UID == "" || ns.DeletionTimestamp != nil {
				continue
			}
			var user iam.User
			err := reader.Get(ctx, client.ObjectKey{Name: tenant}, &user)
			if apierrors.IsNotFound(err) || apimeta.IsNoMatchError(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if user.UID == "" || user.DeletionTimestamp != nil {
				continue
			}
			if activeusers.IsActivated(&user) {
				objects = append(objects, frameworkmesh.DesktopMonitoringGrants(tenant)...)
			}
			if activeusers.IsActivated(&user) && rules.HasReceiver(frameworkmesh.FilesDesktopServer) {
				profile := desired.Files
				if current, ok := rules.PlatformFiles(); ok {
					profile = frameworkmesh.FilesProfile(current)
				}
				if !profile.Enforce {
					for _, entry := range []string{"private", "settings", "share", "client", "desktop"} {
						if hasDesktopFilesAccess(ctx, reader, tenant, entry) {
							objects = append(objects, frameworkmesh.DesktopFilesGrant(tenant, entry)...)
						}
					}
				}
			}
			if desired.Phase == frameworkmesh.StrictMarket && activeusers.IsActivated(&user) {
				enrollment := slices.IndexFunc(desired.Tenants, func(t frameworkmesh.Tenant) bool {
					return t.Name == tenant && t.MarketReader && t.UserUID == string(user.UID)
				})
				if enrollment >= 0 {
					writer := desired.Tenants[enrollment].MarketWriter
					if !writer {
						writer = hasUserMarketInstallGrant(ctx, reader, &user)
					}
					objects = append(objects, frameworkmesh.DesktopMarketGrant(tenant, writer)...)
				}
			}
			grants, err := frameworkmesh.DirectTenantGrants(tenant)
			if err != nil {
				return nil, err
			}
			objects = append(objects, grants...)
			if !slices.ContainsFunc(desired.Tenants, func(t frameworkmesh.Tenant) bool { return t.Name == tenant }) {
				settings, err := frameworkmesh.DirectTenantSettings(tenant)
				if err != nil {
					return nil, err
				}
				objects = append(objects, settings...)
			}
		}
	}
	return objects, nil
}

// Keep the native grant coupled to the original installed Files entitlement.
// An edited binding or a narrowed role cannot grant the old full set of paths.
func hasDesktopFilesAccess(ctx context.Context, reader client.Reader, tenant, entry string) bool {
	space := "user-space-" + tenant
	roleName := tenant + ":files-frontend-svc"
	subject := rbac.Subject{APIGroup: rbac.GroupName, Kind: "User", Name: tenant}
	ref := space + "/files"
	upstream := "files-service.os-framework:80"
	required := []string{"*"}
	switch entry {
	case "private", "share":
	case "desktop":
		roleName = tenant + ":seafile-frontend-domain-desktop"
		ref = tenant + "/desktop"
		upstream = "seafile.os-framework:80"
		required = []string{"/seahub/*"}
	case "settings":
		roleName = tenant + ":files-frontend-domain-settings"
		ref = tenant + "/settings"
		required = []string{"/api/resources/*", "/api/nodes/*"}
	case "client":
		roleName = tenant + ":files-provider-svc"
		subject = rbac.Subject{Kind: "ServiceAccount", Name: "system-frontend", Namespace: space}
		ref = "user-system-" + tenant + "/files"
		required = []string{"/seahub/api/*", "/system/configuration/encoding", "/api/share/smb_share_user/", "/api/search/get_directory/", "/api/search/sync_search/", "/provider/get_search_folder_status", "/provider/update_search_folder_paths", "/provider/get_dataset_folder_status", "/provider/update_dataset_folder_paths"}
	default:
		return false
	}
	bindingName := "user:" + roleName
	if entry == "client" {
		bindingName = "backend:" + tenant + ":system-frontend:files-provider-svc"
	}
	var role rbac.ClusterRole
	var binding rbac.ClusterRoleBinding
	if reader.Get(ctx, client.ObjectKey{Name: roleName}, &role) != nil || reader.Get(ctx, client.ObjectKey{Name: bindingName}, &binding) != nil ||
		role.DeletionTimestamp != nil || binding.DeletionTimestamp != nil || binding.RoleRef != (rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: roleName}) ||
		role.Annotations["provider-registry-ref"] != ref || role.Annotations["provider-service-ref"] != upstream ||
		!slices.ContainsFunc(binding.Subjects, func(s rbac.Subject) bool {
			return s.Kind == subject.Kind && s.Name == subject.Name && s.Namespace == subject.Namespace && (s.APIGroup == subject.APIGroup || s.APIGroup == "")
		}) {
		return false
	}
	for _, path := range required {
		if !slices.ContainsFunc(role.Rules, func(rule rbac.PolicyRule) bool {
			return slices.Contains(rule.Verbs, "*") && slices.Contains(rule.NonResourceURLs, path)
		}) {
			return false
		}
	}
	return true
}

// Fresh installations enroll Market lifecycle separately after activation. A browser
// install may use that permission only while its full user-owned contract exists.
func hasUserMarketInstallGrant(ctx context.Context, reader client.Reader, user *iam.User) bool {
	verified := 0
	for _, want := range marketLifecycleResources(user.Name) {
		if want.GetName() != "market-lifecycle-"+user.Name {
			continue
		}
		current := &unstructured.Unstructured{}
		current.SetGroupVersionKind(want.GroupVersionKind())
		if err := reader.Get(ctx, client.ObjectKeyFromObject(want), current); err != nil ||
			current.GetDeletionTimestamp() != nil || !meta.IsControlledBy(current, user) ||
			current.GetLabels()[marketTenantKey] != user.Name || !frameworkPolicySpecMatches(want, current) {
			return false
		}
		verified++
	}
	return verified == 3
}

func reconcileReleaseObjects(ctx context.Context, dc dynamic.Interface, namespace, scope string, desired []unstructured.Unstructured, tenantUIDs map[string]string) error {
	type key struct{ kind, name string }
	live := map[key]*unstructured.Unstructured{}
	for _, kind := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		gvr, err := frameworkmesh.Resource(kind)
		if err != nil {
			return err
		}
		list, err := dc.Resource(gvr).Namespace(namespace).List(ctx, meta.ListOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for i := range list.Items {
			o := &list.Items[i]
			live[key{kind, o.GetName()}] = o
		}
	}
	wanted := map[key]*unstructured.Unstructured{}
	for i := range desired {
		obj := &desired[i]
		k := key{obj.GetKind(), obj.GetName()}
		if previous := wanted[k]; previous != nil && !frameworkPolicySpecMatches(previous, obj) {
			return fmt.Errorf("conflicting policy definitions for %s/%s", k.kind, k.name)
		}
		wanted[k] = obj
	}
	changed := func(k key) bool {
		current := live[k]
		want := wanted[k]
		return current == nil || want == nil || !frameworkPolicySpecMatches(want, current)
	}
	// A route and its identity can change together. Withdraw the old allow
	// before editing either dependency to avoid combining old and new rules.
	for _, kind := range []string{"AuthorizationPolicy", "MeshTLSAuthentication", "HTTPRoute", "Server"} {
		for k, obj := range live {
			if k.kind != kind || obj.GetLabels()[catalog.OwnerLabel] != catalog.Owner || obj.GetLabels()[frameworkmesh.MigratedLabel] != scope {
				continue
			}
			if wanted[k] != nil {
				if kind != "AuthorizationPolicy" {
					continue
				}
				target, _, _ := unstructured.NestedString(obj.Object, "spec", "targetRef", "name")
				targetKind, _, _ := unstructured.NestedString(obj.Object, "spec", "targetRef", "kind")
				refresh := changed(k)
				if wanted[key{targetKind, target}] != nil {
					refresh = refresh || changed(key{targetKind, target})
				}
				refs, _, _ := unstructured.NestedSlice(obj.Object, "spec", "requiredAuthenticationRefs")
				for _, raw := range refs {
					ref, _ := raw.(map[string]any)
					name, _ := ref["name"].(string)
					if ref["kind"] == "MeshTLSAuthentication" && wanted[key{"MeshTLSAuthentication", name}] != nil {
						refresh = refresh || changed(key{"MeshTLSAuthentication", name})
					}
				}
				if !refresh {
					continue
				}
			}
			if len(obj.GetOwnerReferences()) != 0 || obj.GetAnnotations()["meta.helm.sh/release-name"] != "" {
				return fmt.Errorf("unexpected owner of obsolete %s/%s", kind, k.name)
			}
			gvr, err := frameworkmesh.Resource(kind)
			if err != nil {
				return err
			}
			uid, rv := obj.GetUID(), obj.GetResourceVersion()
			err = dc.Resource(gvr).Namespace(namespace).Delete(ctx, k.name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
			if err != nil && !apierrors.IsNotFound(err) {
				return err
			}
			delete(live, k)
		}
	}
	for _, kind := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		for i := range desired {
			obj := &desired[i]
			k := key{kind, obj.GetName()}
			if kind != obj.GetKind() || wanted[k] != obj {
				continue
			}
			if err := reconcilePolicyObject(ctx, dc, scope, obj, live[k], true, tenantUIDs); err != nil {
				return err
			}
		}
	}
	return nil
}
