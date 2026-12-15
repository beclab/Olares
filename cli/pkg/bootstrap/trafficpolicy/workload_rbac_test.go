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
	for _, ns := range []string{"os-framework", "os-platform", "os-network", "os-protected", "user-space-alice", "user-system-alice", "kubesphere-system"} {
		_, err := admin.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns}}, meta.CreateOptions{})
		if !apierrors.IsAlreadyExists(err) {
			require.NoError(t, err)
		}
	}
	adminConfig := cfg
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
			if o.GetKind() == "ServiceAccount" && cfg == adminConfig {
				_, err := dc.Resource(schema.GroupVersionResource{Version: "v1", Resource: "serviceaccounts"}).Namespace(o.GetNamespace()).Create(ctx, o, meta.CreateOptions{})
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
	webhook, getErr := admin.CoreV1().ServiceAccounts("os-framework").Get(ctx, "search3-validation", meta.GetOptions{})
	require.NoError(t, getErr)
	require.NotNil(t, webhook.AutomountServiceAccountToken)
	require.False(t, *webhook.AutomountServiceAccountToken)
	for _, ns := range []string{"os-framework", "os-platform"} {
		_, getErr := admin.CoreV1().ServiceAccounts(ns).Get(ctx, "os-internal", meta.GetOptions{})
		require.True(t, apierrors.IsNotFound(getErr))
	}
	render := func(path, ns string, cfg *rest.Config) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, path))
		require.NoError(t, err)
		chart := &chartpkg.Chart{Metadata: &chartpkg.Metadata{Name: "identity"}, Templates: []*chartpkg.File{{Name: "templates/fixture.yaml", Data: data}}}
		vals, err := chartutil.ToRenderValues(chart, map[string]any{"bfl": map[string]any{"username": "alice"}}, chartutil.ReleaseOptions{Name: "fixture", Namespace: ns}, nil)
		require.NoError(t, err)
		files, err := engine.Render(chart, vals)
		require.NoError(t, err)
		for _, raw := range files {
			publish(cfg, []byte(raw))
		}
	}
	render("framework/authelia/.olares/config/cluster/deploy/auth_backend_identity.yaml", "os-framework", cfg)
	render("framework/integration/.olares/config/cluster/deploy/provider.yaml", "os-protected", cfg)
	render("framework/integration/.olares/config/cluster/deploy/integration_deploy.yaml", "os-protected", cfg)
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
	auth := as("os-framework", "authelia-backend")
	files := as("os-framework", "files-server")
	search := as("os-framework", "search3")
	monitor := as("os-framework", "search3-monitor")
	validation := as("os-framework", "search3-validation")
	middleware := as("os-platform", "middleware-operator")
	lldap := as("os-platform", "lldap")
	admission := as("os-framework", "app-admission")
	require.Eventually(t, func() bool { return allowed(runtime, "app.bytetrade.io", "applications", "create", "", "") }, 5*time.Second, 100*time.Millisecond)
	require.False(t, allowed(runtime, "", "serviceaccounts/token", "create", "user-system-alice", "user-backend"))
	require.True(t, allowed(runtime, "", "serviceaccounts/token", "create", "user-system-alice", "backup-password-reader"))
	for _, account := range []*rest.Config{runtime, framework, platform, admission, auth, files, search, monitor, validation, middleware, lldap} {
		require.False(t, allowed(account, policyGroup, "platformtrafficpolicies", "update", "", "platform"))
		require.False(t, allowed(account, "", "serviceaccounts/token", "create", "kube-system", controllerName))
		require.False(t, allowed(account, rbacGroup, "clusterroles", "bind", "", "cluster-admin"))
		require.False(t, allowed(account, rbacGroup, "clusterroles", "escalate", "", "cluster-admin"))
		require.False(t, allowed(account, "", "users", "impersonate", "", "admin"))
		require.False(t, allowed(account, "admissionregistration.k8s.io", "validatingadmissionpolicies", "delete", "", "olares-mesh-policy-writer"))
	}
	for _, account := range []*rest.Config{framework, platform, admission, auth, files, search, monitor, validation, middleware, lldap} {
		require.False(t, allowed(account, rbacGroup, "clusterrolebindings", "create", "", ""))
		require.False(t, allowed(account, "", "secrets", "list", "", ""))
		require.False(t, allowed(account, "apps", "deployments", "update", "kube-system", controllerName))
	}
	for _, verb := range []string{"get", "list", "watch"} {
		require.True(t, allowed(runtime, "apps.kubeblocks.io", "clusters", verb, "", ""), verb)
	}
	for _, verb := range []string{"create", "update", "patch", "delete", "deletecollection"} {
		require.False(t, allowed(runtime, "apps.kubeblocks.io", "clusters", verb, "os-platform", ""), verb)
	}
	for _, old := range []*rest.Config{framework, platform} {
		require.False(t, allowed(old, "apps.kubeblocks.io", "clusters", "list", "", ""))
		require.False(t, allowed(old, "", "secrets", "get", "mongodb-middleware", "mongodb-mongodb-account-root"))
		require.False(t, allowed(old, "", "secrets", "get", "os-platform", "lldap-credentials"))
		require.False(t, allowed(old, "", "serviceaccounts/token", "create", "os-framework", "os-internal"))
		require.False(t, allowed(old, "apr.bytetrade.io", "middlewarerequests", "watch", "", ""))
		require.False(t, allowed(old, "iam.kubesphere.io", "users", "list", "", ""))
	}
	require.True(t, allowed(auth, "", "secrets", "get", "os-platform", "lldap-credentials"))
	require.False(t, allowed(auth, "", "secrets", "get", "os-framework", "lldap-credentials"))
	require.True(t, allowed(auth, "authentication.k8s.io", "tokenreviews", "create", "", ""))
	require.True(t, allowed(lldap, "authentication.k8s.io", "tokenreviews", "create", "", ""))
	require.True(t, allowed(files, "", "pods", "watch", "", ""))
	require.True(t, allowed(files, "apps", "statefulsets", "get", "user-space-alice", "bfl"))
	require.False(t, allowed(files, "apps", "statefulsets", "get", "user-space-alice", "other"))
	require.True(t, allowed(files, "", "configmaps", "update", "os-framework", "media-server-config"))
	require.False(t, allowed(files, "", "configmaps", "update", "os-framework", "olares-framework-policy"))
	require.True(t, allowed(files, "sys.bytetrade.io", "sharesambas", "create", "os-framework", ""))
	require.False(t, allowed(files, "sys.bytetrade.io", "sharesambas", "create", "user-space-alice", ""))
	for _, caller := range []*rest.Config{files, search, monitor, validation} {
		require.False(t, allowed(caller, "", "serviceaccounts/token", "create", "os-framework", "files-server"))
		require.False(t, allowed(caller, "", "secrets", "get", "os-platform", "lldap-credentials"))
		require.False(t, allowed(caller, "authentication.k8s.io", "tokenreviews", "create", "", ""))
		require.Equal(t, caller == search || caller == monitor, allowed(caller, "sys.bytetrade.search3", "sharedmonitorsettings", "watch", "", ""))
		require.False(t, allowed(caller, "sys.bytetrade.search3", "sharedmonitorsettings", "update", "os-framework", "test"))
	}
	for _, caller := range []*rest.Config{framework, platform, files, search, monitor, validation, auth, middleware, as("user-space-alice", "files-server")} {
		for _, path := range []string{"account/list", "account/retrieve", "cookie/retrieve"} {
			result, err := kubernetes.NewForConfigOrDie(caller).AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &review.SelfSubjectAccessReview{Spec: review.SelfSubjectAccessReviewSpec{NonResourceAttributes: &review.NonResourceAttributes{Verb: "post", Path: "/olares/integration/native/api/" + path}}}, meta.CreateOptions{})
			require.NoError(t, err)
			require.Equal(t, caller == files && strings.HasPrefix(path, "account/"), result.Status.Allowed, caller.Impersonate.UserName)
		}
	}
	require.True(t, allowed(middleware, "apr.bytetrade.io", "middlewarerequests", "watch", "", ""))
	require.True(t, allowed(middleware, "", "secrets", "get", "mongodb-middleware", "mongodb-mongodb-account-root"))
	require.False(t, allowed(middleware, "", "secrets", "get", "mongodb-middleware", "other"))
	require.True(t, allowed(middleware, "", "secrets", "get", "os-platform", "lldap-pg-secrets"))
	require.False(t, allowed(middleware, "", "secrets", "get", "os-platform", "lldap-credentials"))
	createSecret := func(name string, kind core.SecretType) error {
		_, err := kubernetes.NewForConfigOrDie(middleware).CoreV1().Secrets("os-platform").Create(ctx,
			&core.Secret{ObjectMeta: meta.ObjectMeta{Name: name}, Type: kind}, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
		return err
	}
	require.Eventually(t, func() bool {
		err := createSecret("other", core.SecretTypeOpaque)
		return err != nil && strings.Contains(err.Error(), "olares-traffic-middleware-secret")
	}, 10*time.Second, 100*time.Millisecond)
	require.NoError(t, createSecret("pgcluster-admin", ""))
	require.ErrorContains(t, createSecret("pgcluster-admin", "invalid-type"), "olares-traffic-middleware-secret")
	require.True(t, allowed(middleware, "", "secrets", "get", "os-framework", "files-secrets"))
	require.False(t, allowed(middleware, "", "secrets", "get", "os-framework", "other"))
	require.False(t, allowed(middleware, "", "secrets", "get", "user-space-alice", "lldap-credentials"))
	require.False(t, allowed(middleware, "", "secrets", "get", "os-protected", "infisical-backend"))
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
	render("apps/.olares/config/user/helm-charts/system-apps/templates/middleware-inputs.yaml", "user-space-alice", runtime)
	require.Eventually(t, func() bool {
		return allowed(middleware, "", "secrets", "get", "user-system-alice", "user-service-secrets")
	}, 5*time.Second, 100*time.Millisecond)
	require.True(t, allowed(middleware, "", "secrets", "get", "user-space-alice", "user-service-nats-secret"))
	require.True(t, allowed(middleware, "", "secrets", "get", "user-system-alice", "jfsnotify-secrets"))
	require.False(t, allowed(middleware, "", "secrets", "get", "user-space-alice", "user-service-secrets"))
	require.False(t, allowed(middleware, "", "secrets", "get", "user-system-bob", "user-service-secrets"))
	rbTenant := deploy.RbacV1().RoleBindings("user-space-alice")
	bad, err := rbTenant.Get(ctx, "olares-middleware-user-space", meta.GetOptions{})
	require.NoError(t, err)
	bad.Subjects[0].Name = "os-internal"
	_, err = rbTenant.Update(ctx, bad, meta.UpdateOptions{DryRun: []string{meta.DryRunAll}})
	require.ErrorContains(t, err, "olares-traffic-runtime-bindings")
	for _, pair := range []struct{ ns, app, account string }{
		{"os-framework", "files", "files-server"}, {"os-framework", "authelia-backend", "authelia-backend"},
		{"os-framework", "search3", "search3"}, {"os-framework", "search3monitor", "search3-monitor"},
		{"os-framework", "search3-validation", "search3-validation"}, {"os-platform", "tapr-middleware", "middleware-operator"}, {"os-platform", "lldap", "lldap"},
	} {
		pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "fixture", Namespace: pair.ns, Labels: map[string]string{"app": pair.app}}, Spec: core.PodSpec{ServiceAccountName: pair.account, Containers: []core.Container{{Name: "fixture", Image: "fixture"}}}}
		testPod := func() error {
			_, err := admin.CoreV1().Pods(pair.ns).Create(ctx, pod, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
			return err
		}
		require.NoError(t, testPod(), pair.account)
		pod.Labels["app"] = "unrelated"
		require.ErrorContains(t, testPod(), "olares-traffic-workload-identity")
		pod.Labels["app"] = pair.app
		pod.Spec.ServiceAccountName = "os-internal"
		require.ErrorContains(t, testPod(), "olares-traffic-workload-identity")
	}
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
