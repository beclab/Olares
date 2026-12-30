package upgrade

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/releaseutil"
	"helm.sh/helm/v3/pkg/storage/driver"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

type proxyRole struct{ account, role string }

var proxyServices = sets.New("system-server", "secret", "bfl", "app-service", "authelia-backend-provider", "headscale", "settings", "hami-webui", "hami-scheduler", "media-server-service", "search3", "notifications-server", "files")

func proxyRoles(user string) map[string]proxyRole {
	ns := "user-system-" + user
	ops := ns + ":bytetrade-sys-ops"
	backend := "backend:" + user + ":user-backend:"
	return map[string]proxyRole{
		ops:                               {"bytetrade-sys-ops", "sys-editor-role"},
		ops + ":nonresourceurl":           {"bytetrade-sys-ops", "nonresourceurl-admin"},
		ops + ":rbac":                     {"bytetrade-sys-ops", "rbac-proxy"},
		backend + "settings-provider-svc": {"user-backend", user + ":settings-provider-svc"},
		backend + "download-provider":     {"user-backend", "backend:download-provider"},
		backend + "files-provider":        {"user-backend", "backend:files-provider"},
	}
}

// Bound the legacy Helm operation to the authenticated tenant's release.
// Reject unknown or additional objects rather than pruning by label.
func checkTenantProxy(r *release.Release, name, user string) error {
	if len(validation.IsDNS1123Label(user)) != 0 || r == nil || r.Name != name || (name != "systemserver" && name != "systemserver-"+user) || r.Namespace != "user-space-"+user ||
		r.Chart == nil || r.Chart.Metadata == nil || r.Chart.Metadata.Name != "systemserver" || r.Info == nil || (r.Info.Status != release.StatusDeployed && r.Info.Status != release.StatusFailed) || len(r.Hooks) != 0 {
		return fmt.Errorf("unexpected legacy release %s", name)
	}
	ns := "user-system-" + user
	roles := proxyRoles(user)
	hasProxy := false
	for _, manifest := range releaseutil.SplitManifests(r.Manifest) {
		var o unstructured.Unstructured
		if err := yaml.Unmarshal([]byte(manifest), &o); err != nil {
			return err
		}
		if o.GetKind() == "" && len(o.Object) == 0 {
			continue
		}
		if o.GetName() == "" {
			return fmt.Errorf("unnamed legacy resource")
		}
		switch o.GetKind() {
		case "ClusterRoleBinding":
			expected, ok := roles[o.GetName()]
			var binding rbac.ClusterRoleBinding
			if !ok || o.GetAPIVersion() != rbac.SchemeGroupVersion.String() || o.GetNamespace() != "" ||
				yaml.Unmarshal([]byte(manifest), &binding) != nil ||
				!expected.matches(&binding, ns) {
				return fmt.Errorf("unrelated role binding %s", o.GetName())
			}
			continue
		case "Deployment":
			account, _, _ := unstructured.NestedString(o.Object, "spec", "template", "spec", "serviceAccountName")
			if o.GetAPIVersion() != "apps/v1" || o.GetName() != "system-server" || hasProxy || account != "bytetrade-sys-ops" {
				return fmt.Errorf("unexpected proxy deployment")
			}
			hasProxy = true
		case "ServiceAccount":
			if o.GetAPIVersion() != "v1" || (o.GetName() != "user-backend" && o.GetName() != "bytetrade-sys-ops") {
				return fmt.Errorf("unexpected proxy account")
			}
		case "ConfigMap":
			if o.GetAPIVersion() != "v1" || o.GetName() != "systemserver-proxy-configs" {
				return fmt.Errorf("unexpected proxy configuration")
			}
		case "Service":
			if o.GetAPIVersion() != "v1" || !proxyServices.Has(o.GetName()) {
				return fmt.Errorf("unexpected proxy service")
			}
		default:
			return fmt.Errorf("unexpected resource in legacy proxy release: %s", o.GetKind())
		}
		if o.GetNamespace() != ns {
			return fmt.Errorf("legacy release crosses tenant namespaces")
		}
	}
	if !hasProxy {
		return fmt.Errorf("missing legacy deployment in release")
	}
	return nil
}

// Both stored, API-defaulted specs must match the release before
// removing legacy credential bindings.
func credentialGuard(ctx context.Context, c client.Reader) error {
	for kind, digest := range map[string]string{
		"ValidatingAdmissionPolicy":        "980f1436669ea28d9ce09ccc0d5e2188f6ede97afe7d0f1492f7e62d00f81eba",
		"ValidatingAdmissionPolicyBinding": "36903804f6e017fa15e32ab1cba9261f6611d8245fbe047275dfb666b112e7ba",
	} {
		o := new(unstructured.Unstructured)
		o.SetGroupVersionKind(schema.GroupVersionKind{Group: "admissionregistration.k8s.io", Version: "v1", Kind: kind})
		if err := c.Get(ctx, client.ObjectKey{Name: "lifecycle-credentials.olares.io"}, o); err != nil {
			return err
		}
		raw, err := json.Marshal(o.Object["spec"])
		if err != nil || o.GetDeletionTimestamp() != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != digest {
			return fmt.Errorf("unexpected lifecycle guard %s", kind)
		}
		if kind == "ValidatingAdmissionPolicy" {
			observed, ok, _ := unstructured.NestedInt64(o.Object, "status", "observedGeneration")
			if !ok || observed != o.GetGeneration() {
				return fmt.Errorf("lifecycle guard is not active")
			}
		}
	}
	return nil
}

func retireTenantProxy(ctx context.Context, c client.Client, cfg *action.Configuration, user, admin string, uid types.UID, waitAccess func() error) error {
	if waitAccess == nil {
		return fmt.Errorf("missing access readiness check")
	}
	name := "systemserver"
	if user != admin {
		name += "-" + user
	}
	r, err := cfg.Releases.Last(name)
	missing := errors.Is(err, driver.ErrReleaseNotFound)
	if err == nil && r.Info != nil && r.Info.Status == release.StatusUninstalled {
		live, e := proxyInventory(ctx, c, name, user)
		if e != nil {
			return e
		}
		if len(live) > 0 {
			return fmt.Errorf("legacy proxy reappeared after retirement")
		}
		return waitAccess()
	}
	if !missing {
		if err != nil {
			return err
		}
		if err = checkTenantProxy(r, name, user); err != nil {
			return err
		}
	}
	remaining, err := proxyInventory(ctx, c, name, user)
	if err != nil {
		return err
	}
	if missing && len(remaining) == 0 {
		return waitAccess()
	}
	if err = WaitForTenantUpgrade(ctx, c, user, uid); err != nil {
		return err
	}
	if err = waitAccess(); err != nil {
		return err
	}
	// Authorization can take time. Do not remove the proxy on stale launcher or entry evidence.
	ready, err := tenantUpgradeReady(ctx, c, user, uid)
	if err != nil {
		return err
	}
	if !ready {
		return fmt.Errorf("tenant entry changed during handoff")
	}
	if err = credentialGuard(ctx, c); err != nil {
		return err
	}
	// Helm uninstall deletes by name. Use the verified UID and resource version
	// for every object, then close the matching Helm revision after readback.
	if err = removeProxyRemainder(ctx, c, name, user, remaining); err != nil || missing {
		return err
	}
	last, err := cfg.Releases.Last(name)
	if err != nil {
		return err
	}
	if last.Version != r.Version || last.Manifest != r.Manifest || checkTenantProxy(last, name, user) != nil {
		return fmt.Errorf("proxy revision changed during removal")
	}
	last.Info.Status = release.StatusUninstalled
	last.Info.Description = "Retired after verified mesh handoff"
	return cfg.Releases.Update(last)
}

// Inspect the entire tenant inventory before deleting anything. A missing
// release record never authorizes name-only deletion of a replacement.
func proxyInventory(ctx context.Context, c client.Reader, name, user string) ([]client.Object, error) {
	if len(validation.IsDNS1123Label(user)) != 0 || (name != "systemserver" && name != "systemserver-"+user) {
		return nil, fmt.Errorf("invalid legacy tenant")
	}
	ns := "user-system-" + user
	var found []client.Object
	roles := proxyRoles(user)
	for _, group := range []struct {
		version, kind, namespace string
		names                    []string
	}{
		{rbac.SchemeGroupVersion.String(), "ClusterRoleBinding", "", slices.Sorted(maps.Keys(roles))},
		{"apps/v1", "Deployment", ns, []string{"system-server"}},
		{"v1", "ServiceAccount", ns, []string{"user-backend", "bytetrade-sys-ops"}},
		{"v1", "ConfigMap", ns, []string{"systemserver-proxy-configs"}},
		{"v1", "Service", ns, sets.List(proxyServices)},
	} {
		for _, n := range group.names {
			o := new(unstructured.Unstructured)
			o.SetAPIVersion(group.version)
			o.SetKind(group.kind)
			if err := c.Get(ctx, client.ObjectKey{Namespace: group.namespace, Name: n}, o); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return nil, err
			}
			a := o.GetAnnotations()
			if a["meta.helm.sh/release-name"] != name || a["meta.helm.sh/release-namespace"] != "user-space-"+user || o.GetLabels()["app.kubernetes.io/managed-by"] != "Helm" || o.GetUID() == "" || o.GetResourceVersion() == "" || len(o.GetOwnerReferences()) != 0 || a["helm.sh/resource-policy"] == "keep" {
				return nil, fmt.Errorf("unverified legacy %s %s", group.kind, n)
			}
			if group.kind == "Deployment" {
				account, _, _ := unstructured.NestedString(o.Object, "spec", "template", "spec", "serviceAccountName")
				if account != "bytetrade-sys-ops" {
					return nil, fmt.Errorf("unexpected legacy account")
				}
			}
			if group.kind == "ClusterRoleBinding" {
				var b rbac.ClusterRoleBinding
				raw, err := o.MarshalJSON()
				if err != nil || json.Unmarshal(raw, &b) != nil || !roles[n].matches(&b, ns) {
					return nil, fmt.Errorf("unexpected legacy binding %s", n)
				}
			}
			found = append(found, o)
		}
	}
	legacy, err := legacyFilesInventory(ctx, c, user)
	if err != nil {
		return nil, err
	}
	return append(found, legacy...), nil
}

// The Mesh entry reader cannot delete cluster RBAC. Retire the old node
// routes under the same tenant handoff and UID checks as the Helm proxy.
func legacyFilesInventory(ctx context.Context, c client.Reader, user string) ([]client.Object, error) {
	ns, prefix := "user-system-"+user, user+":files-frontend-domain-"
	var roles rbac.ClusterRoleList
	if err := c.List(ctx, &roles); err != nil {
		return nil, err
	}
	var stale []client.Object
	for i := range roles.Items {
		role := &roles.Items[i]
		node, match := strings.CutPrefix(role.Name, prefix)
		if !match || len(validation.IsDNS1123Subdomain(node)) != 0 ||
			role.Annotations["provider-registry-ref"] != ns+"/files-"+node {
			continue
		}
		host, ok := strings.CutSuffix(role.Annotations["provider-service-ref"], ":80")
		if _, err := netip.ParseAddr(host); !ok || err != nil {
			return nil, fmt.Errorf("unexpected legacy Files target for %s", role.Name)
		}
		var binding rbac.ClusterRoleBinding
		err := c.Get(ctx, client.ObjectKey{Name: "user:" + role.Name}, &binding)
		if err == nil {
			if binding.RoleRef != (rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: role.Name}) ||
				len(binding.Subjects) != 1 || binding.Subjects[0].Kind != "User" || binding.Subjects[0].Name != user {
				return nil, fmt.Errorf("unexpected legacy Files binding %s", binding.Name)
			}
			stale = append(stale, &binding)
		} else if !apierrors.IsNotFound(err) {
			return nil, err
		}
		stale = append(stale, role)
	}
	var services core.ServiceList
	if err := c.List(ctx, &services, client.InNamespace(ns)); err != nil {
		return nil, err
	}
	for i := range services.Items {
		svc := &services.Items[i]
		if !strings.HasPrefix(svc.Name, "files-") || svc.Annotations["olare/files-node-server"] != "true" {
			continue
		}
		if !maps.Equal(svc.Spec.Selector, map[string]string{"app": "systemserver"}) ||
			len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 28080 || svc.Spec.Ports[0].Name != "rbac-proxy" {
			return nil, fmt.Errorf("unexpected legacy Files service %s/%s", ns, svc.Name)
		}
		stale = append(stale, svc)
	}
	for _, o := range stale {
		if o.GetUID() == "" || o.GetResourceVersion() == "" || len(o.GetOwnerReferences()) != 0 ||
			o.GetAnnotations()["meta.helm.sh/release-name"] != "" || o.GetAnnotations()["helm.sh/resource-policy"] == "keep" {
			return nil, fmt.Errorf("unverified legacy Files resource %s", o.GetName())
		}
	}
	return stale, nil
}

func (r proxyRole) matches(b *rbac.ClusterRoleBinding, ns string) bool {
	return b.RoleRef == (rbac.RoleRef{Kind: "ClusterRole", Name: r.role, APIGroup: rbac.GroupName}) && len(b.Subjects) == 1 && b.Subjects[0] == (rbac.Subject{Kind: "ServiceAccount", Name: r.account, Namespace: ns})
}

func removeProxyRemainder(ctx context.Context, c client.Client, name, user string, before []client.Object) error {
	for _, o := range before {
		if o.GetDeletionTimestamp() != nil {
			continue
		}
		uid, rv := o.GetUID(), o.GetResourceVersion()
		if err := c.Delete(ctx, o, client.Preconditions{UID: &uid, ResourceVersion: &rv}); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, time.Minute, true, func(ctx context.Context) (bool, error) {
		live, err := proxyInventory(ctx, c, name, user)
		return len(live) == 0, err
	})
}
