package upgrade

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/beclab/Olares/cli/pkg/systemaccess"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/releaseutil"
	"helm.sh/helm/v3/pkg/storage/driver"
	rbac "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// Bound the legacy Helm operation to the authenticated tenant's release.
// Reject unknown or additional objects rather than pruning by label.
func checkTenantProxy(r *release.Release, name, user string) error {
	if len(validation.IsDNS1123Label(user)) != 0 || r == nil || r.Name != name || (name != "systemserver" && name != "systemserver-"+user) || r.Namespace != "user-space-"+user ||
		r.Chart == nil || r.Chart.Metadata == nil || r.Chart.Metadata.Name != "systemserver" || r.Info == nil || (r.Info.Status != release.StatusDeployed && r.Info.Status != release.StatusFailed) || len(r.Hooks) != 0 {
		return fmt.Errorf("unexpected legacy release %s", name)
	}
	ns := "user-system-" + user
	ops := ns + ":bytetrade-sys-ops"
	backend := "backend:" + user + ":user-backend:"
	roles := map[string]struct{ account, role string }{
		ops:                               {"bytetrade-sys-ops", "sys-editor-role"},
		ops + ":nonresourceurl":           {"bytetrade-sys-ops", "nonresourceurl-admin"},
		ops + ":rbac":                     {"bytetrade-sys-ops", "rbac-proxy"},
		backend + "settings-provider-svc": {"user-backend", user + ":settings-provider-svc"},
		backend + "download-provider":     {"user-backend", "backend:download-provider"},
		backend + "files-provider":        {"user-backend", "backend:files-provider"},
	}
	services := sets.New("system-server", "secret", "bfl", "app-service", "authelia-backend-provider", "headscale", "settings", "hami-webui", "hami-scheduler", "media-server-service", "search3", "notifications-server", "files")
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
				binding.RoleRef != (rbac.RoleRef{Kind: "ClusterRole", Name: expected.role, APIGroup: rbac.GroupName}) ||
				len(binding.Subjects) != 1 || binding.Subjects[0] != (rbac.Subject{Kind: "ServiceAccount", Name: expected.account, Namespace: ns}) {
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
			if o.GetAPIVersion() != "v1" || !services.Has(o.GetName()) {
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

func retireTenantProxy(ctx context.Context, c client.Client, cfg *action.Configuration, user, admin string) error {
	if err := systemaccess.Install(ctx, c, user); err != nil {
		return err
	}
	name := "systemserver"
	if user != admin {
		name += "-" + user
	}
	r, err := cfg.Releases.Last(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = checkTenantProxy(r, name, user); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = credentialGuard(ctx, c); err != nil {
		return err
	}
	uninstall := action.NewUninstall(cfg)
	uninstall.DisableHooks = true
	uninstall.Wait = true
	uninstall.Timeout = 3 * time.Minute
	_, err = uninstall.Run(name)
	return err
}
