package trafficpolicy

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	chartpkg "helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	review "k8s.io/api/authorization/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Test the actual authorization graph including Kubernetes' privilege checks
// on role creation and binding. A successful SSAR alone does not test those.
func checkWorkloadRBAC(t *testing.T, cfg *rest.Config) {
	ctx := t.Context()
	const root = "../../../.."
	admin := kubernetes.NewForConfigOrDie(cfg)
	for _, ns := range []string{"os-framework", "os-platform", "os-network", "os-protected", "user-space-alice"} {
		_, err := admin.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}}, meta.CreateOptions{})
		if !apierrors.IsAlreadyExists(err) {
			require.NoError(t, err)
		}
	}
	publish := func(cfg *rest.Config, raw []byte) {
		t.Helper()
		dc := dynamic.NewForConfigOrDie(cfg)
		dec := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
		for {
			o := &unstructured.Unstructured{}
			if err := dec.Decode(o); err == io.EOF {
				break
			} else {
				require.NoError(t, err)
			}
			if o.GroupVersionKind().Group != rbacGroup {
				continue
			}
			gvr := schema.GroupVersionResource{Group: rbacGroup, Version: "v1", Resource: strings.ToLower(o.GetKind()) + "s"}
			_, err := dc.Resource(gvr).Namespace(o.GetNamespace()).Create(ctx, o, meta.CreateOptions{})
			require.NoError(t, err, "%s/%s", o.GetKind(), o.GetName())
		}
	}
	for _, file := range []string{"system-serviceaccount.yaml", "workload-rbac.yaml", "installer-rbac.yaml"} {
		data, err := os.ReadFile(filepath.Join(root, "build/base-package/wizard/config/settings/templates", file))
		require.NoError(t, err)
		publish(cfg, data)
	}
	as := func(ns, name string) *rest.Config {
		c := rest.CopyConfig(cfg)
		c.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:" + ns + ":" + name, Groups: []string{"system:authenticated", "system:serviceaccounts", "system:serviceaccounts:" + ns}}
		return c
	}
	allowed := func(cfg *rest.Config, group, res, verb, ns, name string) bool {
		resource, sub, _ := strings.Cut(res, "/")
		result, err := kubernetes.NewForConfigOrDie(cfg).AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &review.SelfSubjectAccessReview{Spec: review.SelfSubjectAccessReviewSpec{ResourceAttributes: &review.ResourceAttributes{Verb: verb, Group: group, Resource: resource, Subresource: sub, Namespace: ns, Name: name}}}, meta.CreateOptions{})
		require.NoError(t, err)
		return result.Status.Allowed
	}
	runtime := as("os-framework", "app-service-runtime")
	framework := as("os-framework", "os-internal")
	platform := as("os-platform", "os-internal")
	admission := as("os-framework", "app-admission")
	require.Eventually(t, func() bool { return allowed(runtime, "app.bytetrade.io", "applications", "create", "", "") }, 5*time.Second, 100*time.Millisecond)
	for _, account := range []*rest.Config{runtime, framework, platform, admission} {
		require.False(t, allowed(account, policyGroup, "platformtrafficpolicies", "update", "", "platform"))
		require.False(t, allowed(account, "", "serviceaccounts/token", "create", "kube-system", controllerName))
		require.False(t, allowed(account, rbacGroup, "clusterroles", "bind", "", "cluster-admin"))
		require.False(t, allowed(account, rbacGroup, "clusterroles", "escalate", "", "cluster-admin"))
		require.False(t, allowed(account, "", "users", "impersonate", "", "admin"))
		require.False(t, allowed(account, "admissionregistration.k8s.io", "validatingadmissionpolicies", "delete", "", "olares-mesh-policy-writer"))
	}
	for _, account := range []*rest.Config{framework, platform, admission} {
		require.False(t, allowed(account, rbacGroup, "clusterrolebindings", "create", "", ""))
		require.False(t, allowed(account, "", "secrets", "list", "", ""))
		require.False(t, allowed(account, "apps", "deployments", "update", "kube-system", controllerName))
	}
	require.True(t, allowed(framework, "", "secrets", "get", "os-platform", "lldap-credentials"))
	require.False(t, allowed(framework, "", "secrets", "get", "os-framework", "lldap-credentials"))
	require.True(t, allowed(framework, "", "serviceaccounts/token", "create", "os-framework", "os-internal"))
	require.True(t, allowed(platform, "apr.bytetrade.io", "middlewarerequests", "watch", "", ""))
	require.True(t, allowed(admission, "", "secrets", "get", "os-framework", "authelia-secrets"))
	require.False(t, allowed(admission, "", "secrets", "get", "os-framework", "other"))
	require.False(t, allowed(admission, "", "secrets", "get", "os-platform", "lldap-credentials"))
	require.True(t, allowed(admission, "sys.bytetrade.io", "systemenvs", "watch", "", ""))
	require.True(t, allowed(admission, "admissionregistration.k8s.io", "validatingwebhookconfigurations", "patch", "", "olares-app-access-catalog"))
	require.False(t, allowed(admission, "admissionregistration.k8s.io", "validatingwebhookconfigurations", "patch", "", "other"))
	role := &rbac.ClusterRole{ObjectMeta: meta.ObjectMeta{Name: "olares-release-mesh-writer"}, Rules: []rbac.PolicyRule{{APIGroups: []string{"policy.linkerd.io"}, Resources: []string{"servers"}, Verbs: []string{"create"}}}}
	_, err := admin.RbacV1().ClusterRoles().Create(ctx, role, meta.CreateOptions{})
	require.NoError(t, err)
	deploy := kubernetes.NewForConfigOrDie(runtime)
	abuse := &rbac.RoleBinding{ObjectMeta: meta.ObjectMeta{Name: "olares-mesh-launcher-alice"}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: "app-service-runtime", Namespace: "os-framework"}}, RoleRef: rbac.RoleRef{Kind: "ClusterRole", Name: role.Name, APIGroup: rbacGroup}}
	rb := deploy.RbacV1().RoleBindings("os-framework")
	require.Eventually(t, func() bool {
		_, denied := rb.Create(ctx, abuse, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
		return denied != nil && strings.Contains(denied.Error(), "olares-traffic-runtime-bindings")
	}, 10*time.Second, 100*time.Millisecond)
	_, err = rb.Create(ctx, abuse, meta.CreateOptions{})
	require.ErrorContains(t, err, "olares-traffic-runtime-bindings")
	_, err = deploy.CoreV1().ServiceAccounts("kube-system").Create(ctx, &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "unrelated"}}, meta.CreateOptions{})
	require.ErrorContains(t, err, "olares-traffic-runtime-accounts")
	_, err = deploy.RbacV1().Roles("kube-system").Create(ctx, &rbac.Role{ObjectMeta: meta.ObjectMeta{Name: "unrelated"}}, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
	require.ErrorContains(t, err, "olares-traffic-runtime-rbac-scope")
	// Both the tenant and shared records are writable for challenges.
	// Kubernetes admission must reject an exact forged echo even when
	// submitted by the installer, who owns the release bootstrap.
	for _, space := range []string{"kube-system", "user-space-alice"} {
		cms := deploy.CoreV1().ConfigMaps(space)
		if space != "kube-system" {
			_, err = cms.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: controllerName, Namespace: space}}, meta.CreateOptions{})
			require.NoError(t, err)
		}
		rec, err := cms.Get(ctx, controllerName, meta.GetOptions{})
		require.NoError(t, err)
		if rec.Data == nil {
			rec.Data = map[string]string{}
		}
		rec.Data["jwks-request"] = "challenge"
		rec, err = cms.Update(ctx, rec, meta.UpdateOptions{})
		require.NoError(t, err)
		frozen := rec.DeepCopy()
		immutable := true
		frozen.Immutable = &immutable
		_, err = cms.Update(ctx, frozen, meta.UpdateOptions{DryRun: []string{meta.DryRunAll}})
		require.ErrorContains(t, err, "olares-traffic-receipts")
		rec.Data["jwks-ready"] = "challenge"
		_, err = cms.Update(ctx, rec, meta.UpdateOptions{DryRun: []string{meta.DryRunAll}})
		require.ErrorContains(t, err, "Only the traffic policy controller may publish installation observations.")
		_, err = admin.CoreV1().ConfigMaps(space).Update(ctx, rec, meta.UpdateOptions{DryRun: []string{meta.DryRunAll}})
		require.ErrorContains(t, err, "Only the traffic policy controller may publish installation observations.")
	}
	const lookup = "olares-admission-caller-secrets"
	ns, err := deploy.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "reader-alice", Labels: map[string]string{"gateway.olares.io/in-cluster-caller": "true"}}}, meta.CreateOptions{})
	require.NoError(t, err)
	view := &rbac.RoleBinding{
		ObjectMeta: meta.ObjectMeta{Name: lookup, Namespace: ns.Name, OwnerReferences: []meta.OwnerReference{{APIVersion: "v1", Kind: "Namespace", Name: ns.Name, UID: ns.UID}}},
		RoleRef:    rbac.RoleRef{APIGroup: rbacGroup, Kind: "ClusterRole", Name: lookup},
		Subjects:   []rbac.Subject{{Kind: "ServiceAccount", Name: "app-admission", Namespace: "os-framework"}},
	}
	bindings := deploy.RbacV1().RoleBindings(ns.Name)
	require.False(t, allowed(admission, "", "secrets", "get", ns.Name, "volume"))
	fake := view.DeepCopy()
	fake.Subjects[0].Name = "os-internal"
	_, err = bindings.Create(ctx, fake, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
	require.ErrorContains(t, err, "olares-traffic-runtime-bindings")
	_, err = bindings.Create(ctx, view, meta.CreateOptions{})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return allowed(admission, "", "secrets", "get", ns.Name, "volume") }, 5*time.Second, 100*time.Millisecond)
	require.False(t, allowed(admission, "", "secrets", "list", ns.Name, ""))
	require.False(t, allowed(admission, "", "secrets", "get", "user-space-alice", "volume"))
	require.NoError(t, bindings.Delete(ctx, lookup, meta.DeleteOptions{}))
	require.Eventually(t, func() bool { return !allowed(admission, "", "secrets", "get", ns.Name, "volume") }, 5*time.Second, 100*time.Millisecond)
	chart, err := loader.Load(filepath.Join(root, "framework/bfl/.olares/config/launcher"))
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(root, "framework/l4-bfl-proxy/.olares/Olares.yaml"))
	require.NoError(t, err)
	chart.Files = append(chart.Files, &chartpkg.File{Name: "l4-proxy-release.yaml", Data: data})
	vals, err := chartutil.ToRenderValues(chart, map[string]any{"rootPath": "/olares", "bfl": map[string]any{"username": "alice"}, "cluster": map[string]any{"arch": "amd64"}}, chartutil.ReleaseOptions{Name: "launcher-alice", Namespace: "user-space-alice"}, nil)
	require.NoError(t, err)
	rendered, err := engine.Render(chart, vals)
	require.NoError(t, err)
	for _, raw := range rendered {
		publish(runtime, []byte(raw))
	}
	// The provider ClusterRole is first available at system-apps install.
	provider, err := os.ReadFile(filepath.Join(root, "apps/.olares/config/user/helm-charts/system-apps/templates/app-service-provider.yaml"))
	require.NoError(t, err)
	providerChart := &chartpkg.Chart{Metadata: &chartpkg.Metadata{Name: "system-apps"}, Templates: []*chartpkg.File{{Name: "templates/app-service-provider.yaml", Data: provider}}}
	rendered, err = engine.Render(providerChart, vals)
	require.NoError(t, err)
	for _, raw := range rendered {
		publish(runtime, []byte(raw))
	}
	bfl := as("user-space-alice", "bytetrade-controller")
	require.Eventually(t, func() bool { return allowed(bfl, "iam.kubesphere.io", "users", "update", "", "alice") }, 5*time.Second, 100*time.Millisecond)
	require.False(t, allowed(bfl, "iam.kubesphere.io", "users", "update", "", "bob"))
	require.True(t, allowed(bfl, "", "secrets", "get", "os-platform", "lldap-credentials"))
	require.False(t, allowed(bfl, "", "secrets", "get", "user-space-bob", "lldap-credentials"))
	require.True(t, allowed(bfl, "apps", "deployments", "patch", "os-network", "l4-bfl-proxy"))
	require.False(t, allowed(bfl, "apps", "deployments", "patch", "os-network", "other"))
	require.False(t, allowed(bfl, rbacGroup, "clusterrolebindings", "create", "", ""))
	// BFL uses server-side apply for the first activation. A permission
	// check for patch alone cannot prove the absent-object case.
	image, err := activationProxyImage(writePinnedFixture(t))
	require.NoError(t, err)
	fixture, err := os.ReadFile("testdata/activation-proxy.json")
	require.NoError(t, err)
	apply := func(ns, name, image string) error {
		proxy := &unstructured.Unstructured{}
		require.NoError(t, proxy.UnmarshalJSON(fixture))
		proxy.SetName(name)
		proxy.SetNamespace(ns)
		pod := proxy.Object["spec"].(object)["template"].(object)["spec"].(object)
		pod["containers"].([]any)[0].(object)["image"] = image
		body, err := json.Marshal(proxy)
		require.NoError(t, err)
		_, err = kubernetes.NewForConfigOrDie(bfl).AppsV1().Deployments(ns).Patch(ctx, name, types.ApplyPatchType, body, meta.PatchOptions{FieldManager: "envtest", DryRun: []string{meta.DryRunAll}})
		return err
	}
	require.NoError(t, apply("os-network", "l4-bfl-proxy", image))
	require.ErrorContains(t, apply("os-network", "l4-bfl-proxy", "invalid.local/other"), "olares-traffic-activation-proxy")
	require.NoError(t, apply("user-space-alice", "reverse-proxy-agent", "invalid.local/fixture"))
	require.True(t, apierrors.IsForbidden(apply("os-network", "other", image)))
	require.True(t, apierrors.IsForbidden(apply("user-space-bob", "reverse-proxy-agent", image)))
}
