//go:build accessenvtest

package webhook

import (
	"context"
	"encoding/pem"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	apphelm "github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/release"
	apps "k8s.io/api/apps/v1"
	authn "k8s.io/api/authentication/v1"
	authz "k8s.io/api/authorization/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestAutomaticAccessHandoff(t *testing.T) {
	ctx := t.Context()
	paths, err := filepath.Glob("../../.olares/config/cluster/crds/*.access.olares.io.yaml")
	require.NoError(t, err)
	require.Len(t, paths, 3)
	paths = append(paths, "../../.olares/config/cluster/crds/app.bytetrade.io_applications.yaml", "../../.olares/config/cluster/crds/app.bytetrade.io_applicationmanagers.yaml")
	paths = append(paths, "../../../../cli/pkg/kubesphere/plugins/files/build/ks-core-config/crds/iam.kubesphere.io_users.yaml")
	env := &envtest.Environment{UseExistingCluster: ptr.To(false), CRDDirectoryPaths: paths, ErrorIfCRDPathMissing: true}
	config, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	config.QPS, config.Burst = 200, 300
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, app.AddToScheme(scheme))
	require.NoError(t, iam.AddToScheme(scheme))
	c, err := client.New(config, client.Options{Scheme: scheme})
	require.NoError(t, err)
	k, err := kubernetes.NewForConfig(config)
	require.NoError(t, err)
	dc, err := dynamic.NewForConfig(config)
	require.NoError(t, err)
	wh := Webhook{kubeClient: k, allocationClient: dc}
	server := httptest.NewTLSServer(wh.AccessValidator())
	defer server.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	create := func(o client.Object) { t.Helper(); require.NoError(t, c.Create(ctx, o)) }
	control := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: access.Namespace, Labels: map[string]string{access.ManagedKey: "true"}}}
	create(control)
	t.Setenv("TRAFFIC_GUARD_UID", "auto")
	require.NoError(t, access.ResolveInstallation(ctx, c, "TRAFFIC_GUARD_UID"))
	require.Equal(t, string(control.UID), os.Getenv("TRAFFIC_GUARD_UID"))
	for _, role := range access.WriterRoles() {
		create(&core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: access.Namespace, Name: role.Name}})
	}
	dst := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: frameworkNS}}
	create(dst)
	d, sa := accessWorkload(frameworkNS, "app-service", "app-service-runtime")
	create(sa)
	check := runtimePermissions(t, c, k)
	// Bootstrap the fixture before the production in-cluster admission URL is registered.
	token, err := k.CoreV1().ServiceAccounts(frameworkNS).CreateToken(ctx, "app-service-runtime", &authn.TokenRequest{}, metav1.CreateOptions{})
	require.NoError(t, err)
	runtimeCfg := rest.AnonymousClientConfig(config)
	runtimeCfg.BearerToken = token.Status.Token
	runtimeClient, err := kubernetes.NewForConfig(runtimeCfg)
	require.NoError(t, err)
	review, err := runtimeClient.AuthenticationV1().TokenReviews().Create(ctx, &authn.TokenReview{Spec: authn.TokenReviewSpec{Token: runtimeCfg.BearerToken}}, metav1.CreateOptions{})
	require.NoError(t, err)
	require.True(t, review.Status.Authenticated)
	require.Equal(t, "system:serviceaccount:os-framework:app-service-runtime", review.Status.User.Username)
	d.Spec.Template.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
	image := "beclab/app-service@sha256:" + strings.Repeat("a", 64)
	d.Spec.Template.Spec.Containers[0].Name = "app-service"
	d.Spec.Template.Spec.Containers[0].Image = image
	sts := &apps.StatefulSet{ObjectMeta: d.ObjectMeta, Spec: apps.StatefulSetSpec{ServiceName: "app-service", Selector: d.Spec.Selector, Template: d.Spec.Template}}
	sync := func() error { return wh.syncAccess(ctx, c, ca, control.UID) }
	require.Error(t, sync())
	check(frameworkNS, "networkpolicies", "create", "", false)
	create(sts)
	checkRolloutImage(t, c, sts, image)
	require.ErrorContains(t, sync(), "not found")
	executor, _ := accessWorkload(access.Namespace, access.Executor, access.Executor)
	executor.Annotations = map[string]string{network.InstallationKey: string(control.UID), "meta.helm.sh/release-name": "traffic-policy-controller", "meta.helm.sh/release-namespace": access.Namespace}
	executor.Spec.Strategy.Type = apps.RecreateDeploymentStrategyType
	executor.Spec.Template.Spec.Containers = []core.Container{{Name: "executor", Image: image, Command: []string{"/traffic-policy-controller"}, Env: []core.EnvVar{{Name: "TRAFFIC_INSTALLATION_UID", Value: string(control.UID)}}, SecurityContext: &core.SecurityContext{ReadOnlyRootFilesystem: ptr.To(true)}}}
	create(executor)
	ready := func(o *apps.Deployment) {
		o.Status.Replicas = 1
		o.Status.ReadyReplicas = 1
		o.Status.ObservedGeneration = o.Generation
		require.NoError(t, c.Status().Update(ctx, o))
	}
	ready(executor)
	require.ErrorContains(t, sync(), "mesh-inbound")
	transport := func(ns *core.Namespace) {
		catalog, e := network.Load()
		require.NoError(t, e)
		policies, e := catalog.Compile(network.Inputs{Namespace: ns, JWKS: 8444})
		require.NoError(t, e)
		for _, p := range policies {
			if p.Name == "mesh-inbound" {
				p.Annotations[network.InstallationKey] = string(control.UID)
				create(&p)
				return
			}
		}
		t.Fatal("expected native mesh transport")
	}
	transport(dst)
	conflict := &net.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "outside", Namespace: frameworkNS}, Spec: net.NetworkPolicySpec{PolicyTypes: []net.PolicyType{net.PolicyTypeEgress}}}
	create(conflict)
	wh.caFile = filepath.Join(t.TempDir(), "ca.crt")
	require.NoError(t, os.WriteFile(wh.caFile, ca, 0600))
	run, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan struct{})
	go func() { defer close(done); wh.SyncAccess(run, c) }()
	require.Eventually(t, func() bool {
		return c.Get(ctx, client.ObjectKeyFromObject(control), control) == nil && control.Annotations[access.NamespacesKey] != ""
	}, 10*time.Second, 50*time.Millisecond)
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("bootstrap did not stop with admission")
	}
	require.NoError(t, sync())
	r := access.Registry{Client: k, Dynamic: dc}
	a, err := r.Guarded(ctx, control.UID)
	require.NoError(t, err)
	require.Len(t, a.Fences, 1)
	require.Equal(t, dst.UID, a.Fences[frameworkNS].UID)
	require.True(t, a.Fences[frameworkNS].Mesh)
	check(frameworkNS, "networkpolicies", "create", "", false)
	read := func() *apps.Deployment {
		t.Helper()
		o := new(apps.Deployment)
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: access.Namespace, Name: access.Executor}, o))
		return o
	}
	dep := read()
	checkSingleton := func(d *apps.Deployment) {
		t.Helper()
		require.Equal(t, int32(1), *d.Spec.Replicas)
		require.Equal(t, apps.DeploymentStrategy{Type: apps.RecreateDeploymentStrategyType}, d.Spec.Strategy)
	}
	checkSingleton(dep)
	// Upgrade an existing deployment, clearing defaulted rolling-update fields.
	legacy := dep.DeepCopy()
	legacy.Spec.Replicas = ptr.To(int32(2))
	legacy.Spec.Strategy = apps.DeploymentStrategy{Type: apps.RollingUpdateDeploymentStrategyType}
	require.NoError(t, c.Update(ctx, legacy))
	require.NotNil(t, read().Spec.Strategy.RollingUpdate)
	require.ErrorContains(t, sync(), "release traffic controller")
	legacy.Spec = dep.Spec
	require.NoError(t, c.Update(ctx, legacy))
	ready(legacy)
	require.NoError(t, sync())
	dep = read()
	require.Equal(t, legacy.UID, dep.UID)
	checkSingleton(dep)
	p := dep.Spec.Template.Spec
	require.Equal(t, access.Executor, p.ServiceAccountName)
	require.Equal(t, image, p.Containers[0].Image)
	require.Equal(t, string(control.UID), p.Containers[0].Env[0].Value)
	require.True(t, *p.Containers[0].SecurityContext.ReadOnlyRootFilesystem)
	require.NoError(t, sync())
	require.Equal(t, dep.ResourceVersion, read().ResourceVersion)

	// No Pod or workload-derived owner exists before Helm installs the chart.
	chartNS := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "notes-alice", Labels: map[string]string{
		constants.ApplicationNameLabel: "notes", constants.ApplicationInstallUserLabel: "alice",
	}}}
	create(chartNS)
	manager := &app.ApplicationManager{ObjectMeta: metav1.ObjectMeta{Name: "notes-alice"}, Spec: app.ApplicationManagerSpec{
		AppName: "notes", AppOwner: "bob", AppNamespace: chartNS.Name, OpType: "install", Source: "market", Type: "app",
	}}
	create(manager)
	syncRoles := func() { t.Helper(); require.NoError(t, syncDependencies(ctx, c, control.UID)) }
	syncRoles()
	check(chartNS.Name, "secrets", "list", "", false)
	manager.Spec.AppOwner = "alice"
	require.NoError(t, c.Update(ctx, manager))
	syncRoles()
	for _, verb := range []string{"list", "get", "create", "update", "delete"} {
		check(chartNS.Name, "secrets", verb, "olares-cli-credential", true)
	}
	check("os-platform", "secrets", "list", "", false)
	check("os-framework", "secrets", "list", "", false)
	check(chartNS.Name, "secrets", "watch", "", false)
	t.Setenv("HELM_DRIVER", "secret")
	action, _, err := apphelm.InitConfig(runtimeCfg, chartNS.Name)
	require.NoError(t, err)
	history := action.Releases
	revision := &release.Release{Name: "notes", Namespace: chartNS.Name, Version: 1, Info: &release.Info{Status: release.StatusDeployed}}
	require.NoError(t, history.Create(revision))
	revision.Info.Description = "upgraded"
	require.NoError(t, history.Update(revision))
	latest, err := history.Last("notes")
	require.NoError(t, err)
	require.Equal(t, "upgraded", latest.Info.Description)
	_, err = history.Delete("notes", 1)
	require.NoError(t, err)
	_, err = runtimeClient.CoreV1().Secrets("os-platform").List(ctx, metav1.ListOptions{})
	require.True(t, apierrors.IsForbidden(err))
	require.NoError(t, c.Delete(ctx, manager))
	syncRoles()
	check(chartNS.Name, "secrets", "list", "", false)
	bob := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "bob"}}
	bob.Spec.Email = "bob@example.test"
	create(bob)
	tenant := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-bob", Labels: map[string]string{
		security.NamespaceOwnerLabel: "bob", security.NamespaceTypeLabel: security.UserSpace, security.TenantUID: string(bob.UID),
	}}}
	create(tenant)
	inputs := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-system-bob", Labels: map[string]string{
		security.NamespaceOwnerLabel: "bob", security.NamespaceTypeLabel: security.Internal, security.TenantUID: string(bob.UID),
	}}}
	create(inputs)
	syncRoles()
	check(inputs.Name, "secrets", "list", "", false)
	check(inputs.Name, "secrets", "get", "unrelated", false)
	check(inputs.Name, "secrets", "get", "user-service-secrets", true)
	verifyProviderRoles(t, runtimeClient)
	require.NoError(t, apphelm.WaitForReleaseAccess(ctx, runtimeClient, tenant.Name))
	check(tenant.Name, "secrets", "list", "", true)
	require.NoError(t, c.Delete(ctx, bob))
	replacement := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "bob"}, Spec: bob.Spec}
	create(replacement)
	require.NotEqual(t, bob.UID, replacement.UID)
	syncRoles()
	check(tenant.Name, "secrets", "list", "", false)
	check(tenant.Name, "secrets", "get", "caller-jwt", false)
	check(inputs.Name, "secrets", "get", "caller-jwt", false)
	check(inputs.Name, "secrets", "get", "user-service-secrets", false)
	// A pre-existing tenant can arrive after the initial admission startup.
	src := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-space-alice", Labels: map[string]string{"bytetrade.io/ns-owner": "alice", "bytetrade.io/ns-type": "user-space"}}}
	create(src)
	transport(src)
	d, sa = accessWorkload(src.Name, "olares-app-deployment", "system-frontend")
	create(sa)
	create(d)
	application := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"name": "olares-app", "appid": "olares-app", "owner": "alice", "namespace": src.Name, "deployment": d.Name, "isSysApp": true}}}
	application.SetGroupVersionKind(access.Applications.GroupVersion().WithKind("Application"))
	application.SetName(app.AppResourceName("olares-app", src.Name))
	create(application)
	require.NoError(t, sync())
	require.Equal(t, dep.ResourceVersion, read().ResourceVersion)
	check(src.Name, "networkpolicies", "create", "", false)
	check(src.Name, "secrets", "get", "caller-jwt", true)
	check(src.Name, "secrets", "get", "caller-jwt-issuer-keys", false)
	application.SetAnnotations(map[string]string{access.WorkloadKey: string(d.UID), access.AccountKey: string(sa.UID)})
	require.NoError(t, c.Update(ctx, application))
	require.NoError(t, sync())
	a, err = r.Guarded(ctx, control.UID)
	require.NoError(t, err)
	check(src.Name, "networkpolicies", "create", "", false)
	require.Equal(t, src.UID, a.Fences[src.Name].UID)
	require.False(t, a.Fences[src.Name].Mesh)
	updated := read()
	checkSingleton(updated)
	require.Equal(t, dep.UID, updated.UID)
	require.Equal(t, dep.ResourceVersion, updated.ResourceVersion)
	var role rbac.Role
	key := client.ObjectKey{Namespace: src.Name, Name: access.Executor + "-runtime"}
	require.NoError(t, c.Get(ctx, key, &role))
	require.NoError(t, sync())
	require.Equal(t, updated.ResourceVersion, read().ResourceVersion)
	unexpected := read()
	unexpected.Spec.Template.Spec.Containers[0].Command = []string{"/other"}
	require.NoError(t, c.Update(ctx, unexpected))
	require.ErrorContains(t, sync(), "release traffic controller")
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(updated), unexpected))
	unexpected.Spec.Template = updated.Spec.Template
	require.NoError(t, c.Update(ctx, unexpected))
	ready(unexpected)
	cred := &rbac.RoleBinding{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: src.Name, Name: "olares-application-credentials"}, cred))
	cred.Annotations = nil
	require.NoError(t, c.Update(ctx, cred))
	require.ErrorContains(t, sync(), "foreign access binding")
	check(src.Name, "secrets", "list", "", false)
	cred.Annotations = map[string]string{access.InstallationKey: string(control.UID)}
	require.NoError(t, c.Update(ctx, cred))
	require.NoError(t, sync())
	role.Annotations = nil
	require.NoError(t, c.Update(ctx, &role))
	require.ErrorContains(t, sync(), "foreign")
	require.Error(t, wh.syncAccess(ctx, c, ca, "replaced"))
}

func checkRolloutImage(t *testing.T, c client.Client, sts *apps.StatefulSet, image string) {
	t.Helper()
	ctx := t.Context()
	setImage := func(name string) {
		sts.Spec.Template.Spec.Containers[0].Image = name
		require.NoError(t, c.Update(ctx, sts))
	}
	tag := "beclab/app-service:1.12.9-123456789"
	setImage(tag)
	pod := &core.Pod{ObjectMeta: metav1.ObjectMeta{Name: "app-service-0", Namespace: frameworkNS}, Spec: sts.Spec.Template.Spec}
	require.NoError(t, c.Create(ctx, pod))
	check := func(ready bool, statusImage, id string, valid bool) {
		t.Helper()
		pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "app-service", Image: statusImage, ImageID: id, Ready: ready}}
		require.NoError(t, c.Status().Update(ctx, pod))
		got, err := executorImage(ctx, c)
		if !valid {
			require.Error(t, err)
			require.Empty(t, got)
			return
		}
		require.NoError(t, err)
		require.Equal(t, image, got)
	}
	check(true, tag, image, false)
	pod.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(sts, apps.SchemeGroupVersion.WithKind("StatefulSet"))}
	require.NoError(t, c.Update(ctx, pod))
	check(false, tag, image, false)
	check(true, tag+"old", image, false)
	check(true, tag, strings.Replace(image, "beclab", "other", 1), false)
	check(true, tag, strings.Split(image, "@")[1], false)
	check(true, "docker.io/"+tag, "docker-pullable://docker.io/"+image, true)
	setImage(image)
}

func runtimePermissions(t *testing.T, c client.Client, k kubernetes.Interface) func(string, string, string, string, bool) {
	t.Helper()
	ctx := t.Context()
	for _, ns := range []string{"os-gateway", "os-platform"} {
		require.NoError(t, c.Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
	}
	for _, name := range []string{"appservice_runtime.yaml", "appservice_dependencies.yaml"} {
		data, err := os.ReadFile("../../.olares/config/cluster/deploy/" + name)
		require.NoError(t, err)
		ch := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}, Templates: []*chart.File{{Name: "templates/runtime.yaml", Data: data}}}
		files, err := engine.Render(ch, map[string]any{"Values": map[string]any{}})
		require.NoError(t, err)
		decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(strings.TrimSpace(files["release/templates/runtime.yaml"])), 4096)
		for {
			var obj unstructured.Unstructured
			err = decoder.Decode(&obj)
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			if len(obj.Object) > 0 && obj.GetKind() != "ServiceAccount" {
				require.NoError(t, c.Create(ctx, &obj))
			}
		}
	}
	check := func(ns, resource, verb, name string, want bool) {
		t.Helper()
		attr := authz.ResourceAttributes{Namespace: ns, Resource: resource, Verb: verb, Name: name}
		if resource == "networkpolicies" {
			attr.Group = "networking.k8s.io"
		}
		spec := authz.SubjectAccessReviewSpec{User: "system:serviceaccount:os-framework:app-service-runtime", ResourceAttributes: &attr}
		require.Eventually(t, func() bool {
			s, err := k.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authz.SubjectAccessReview{Spec: spec}, metav1.CreateOptions{})
			return err == nil && s.Status.EvaluationError == "" && s.Status.Allowed == want
		}, 3*time.Second, 30*time.Millisecond, "%s %s/%s in %s", verb, resource, name, ns)
	}
	check("os-gateway", "secrets", "watch", "", true)
	check("", "secrets", "list", "", false)
	check(frameworkNS, "secrets", "get", "caller-jwt-issuer-keys", true)
	check(frameworkNS, "secrets", "get", "other", false)
	check("os-platform", "secrets", "get", "lldap-credentials", true)
	check("os-platform", "secrets", "update", "lldap-credentials", false)
	return check
}

// Exercise API-server privilege escalation checks with the actual Helm rules.
// A ClusterRole CREATE permission alone is insufficient to install providers.
func verifyProviderRoles(t *testing.T, k kubernetes.Interface) {
	t.Helper()
	var paths []string
	for _, pattern := range []string{
		"../../../../apps/.olares/config/user/helm-charts/system-apps/templates/*-provider.yaml",
		"../../../*/.olares/config/user/helm-charts/*/templates/provider.yaml",
		"../../../bfl/.olares/config/launcher/templates/provider.yaml",
	} {
		matches, err := filepath.Glob(pattern)
		require.NoError(t, err)
		require.NotEmpty(t, matches)
		paths = append(paths, matches...)
	}
	api := k.RbacV1().ClusterRoles()
	count := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		chart := &chart.Chart{Metadata: &chart.Metadata{Name: "test"}, Templates: []*chart.File{{Name: "templates/provider.yaml", Data: data}}}
		files, err := engine.Render(chart, map[string]any{"Values": map[string]any{"bfl": map[string]any{"username": "bob"}}, "Release": map[string]any{"Namespace": "user-space-bob"}})
		require.NoError(t, err)
		dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(files["test/templates/provider.yaml"]), 4096)
		for {
			var role rbac.ClusterRole
			err = dec.Decode(&role)
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			if role.Kind != "ClusterRole" {
				continue
			}
			for _, rule := range role.Rules {
				require.NotContains(t, rule.NonResourceURLs, "*", path)
				require.NotContains(t, rule.Verbs, "*", path)
			}
			_, err = api.Create(t.Context(), &role, metav1.CreateOptions{})
			require.NoError(t, err, path)
			count++
		}
	}
	require.Greater(t, count, 20)
	bad := &rbac.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "unrestricted-provider"}, Rules: []rbac.PolicyRule{{NonResourceURLs: []string{"*"}, Verbs: []string{"*"}}}}
	for _, rule := range []rbac.PolicyRule{
		bad.Rules[0],
		{NonResourceURLs: []string{"/app-service/*"}, Verbs: []string{"*"}},
		{NonResourceURLs: []string{"*"}, Verbs: []string{"get"}},
		{NonResourceURLs: []string{"/debug/pprof/*", "/logs/*", "/metrics"}, Verbs: []string{"get"}},
	} {
		bad.Rules = []rbac.PolicyRule{rule}
		_, err := api.Create(t.Context(), bad, metav1.CreateOptions{})
		require.True(t, apierrors.IsForbidden(err), "%v: %v", rule, err)
	}
}
