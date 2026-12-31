package webhook

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/utils/maclease"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/pkg/generated/clientset/versioned"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/releaseutil"
	admission "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	coord "k8s.io/api/coordination/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

const (
	overlayAppPolicy   = "olares-overlay-application"
	overlayLeasePolicy = "olares-overlay-lease"
	overlayBindings    = "../../.olares/config/cluster/deploy/appadmission_overlay.yaml"
)

// Settings installs the guards and unbound roles before os-framework binds them.
// Check the grant scope even on CI versions that predate ValidatingAdmissionPolicy.
func TestOverlayAdmissionPermissions(t *testing.T) {
	var objects, grants []client.Object
	var policies, bindings []string
	var appRules, leaseRules []rbac.PolicyRule
	allocator := []rbac.Subject{{Kind: "ServiceAccount", Name: "app-admission", Namespace: "os-framework"}}
	decoder := scheme.Codecs.UniversalDeserializer()
	for _, path := range []string{
		"../../../../build/base-package/wizard/config/settings/templates/overlay-admission.yaml",
		"../../.olares/config/cluster/deploy/appadmission_rbac.yaml",
		overlayBindings,
	} {
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, doc := range releaseutil.SplitManifests(string(b)) {
			raw, _, err := decoder.Decode([]byte(doc), nil, nil)
			require.NoError(t, err)
			obj := raw.(client.Object)
			if obj.GetName() == "olares-app-admission" {
				objects = append(objects, obj)
				continue
			}
			if obj.GetName() != overlayAppPolicy && obj.GetName() != overlayLeasePolicy {
				continue
			}
			if path == overlayBindings {
				grants = append(grants, obj)
			} else {
				objects = append(objects, obj)
			}
			switch v := obj.(type) {
			case *admission.ValidatingAdmissionPolicy:
				require.NotEmpty(t, v.Spec.Validations)
				require.Equal(t, ptr.To(admission.Fail), v.Spec.FailurePolicy)
				policies = append(policies, v.Name)
			case *admission.ValidatingAdmissionPolicyBinding:
				require.Equal(t, v.Name, v.Spec.PolicyName)
				require.Equal(t, []admission.ValidationAction{admission.Deny}, v.Spec.ValidationActions)
				bindings = append(bindings, v.Name)
			case *rbac.ClusterRole:
				require.Equal(t, overlayAppPolicy, v.Name)
				appRules = v.Rules
			case *rbac.Role:
				require.Equal(t, overlayLeasePolicy, v.Name)
				require.Equal(t, maclease.Namespace, v.Namespace)
				leaseRules = v.Rules
			case *rbac.ClusterRoleBinding:
				require.Equal(t, overlayBindings, path)
				require.Equal(t, overlayAppPolicy, v.RoleRef.Name)
				require.Equal(t, allocator, v.Subjects)
			case *rbac.RoleBinding:
				require.Equal(t, overlayBindings, path)
				require.Equal(t, maclease.Namespace, v.Namespace)
				require.Equal(t, overlayLeasePolicy, v.RoleRef.Name)
				require.Equal(t, allocator, v.Subjects)
			}
		}
	}
	require.ElementsMatch(t, []string{overlayAppPolicy, overlayLeasePolicy}, policies)
	require.ElementsMatch(t, policies, bindings)
	require.Len(t, grants, 2)
	require.Equal(t, []rbac.PolicyRule{{
		APIGroups: []string{"app.bytetrade.io"},
		Resources: []string{"applications", "applications/finalizers"},
		Verbs:     []string{"update"},
	}}, appRules)
	require.Equal(t, []rbac.PolicyRule{{
		APIGroups: []string{"coordination.k8s.io"},
		Resources: []string{"leases"},
		Verbs:     []string{"get", "create", "update"},
	}}, leaseRules)

	t.Run("APIServer", func(t *testing.T) {
		testOverlayAdmissionWithAPIServer(t, objects, grants)
	})
}

func testOverlayAdmissionWithAPIServer(t *testing.T, objects, grants []client.Object) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set")
	}
	const crds = "../../.olares/config/cluster/crds/app.bytetrade.io_"
	env := envtest.Environment{
		UseExistingCluster: ptr.To(false),
		CRDInstallOptions: envtest.CRDInstallOptions{
			Paths:              []string{crds + "applications.yaml", crds + "overlaymacallocations.yaml"},
			ErrorIfPathMissing: true,
		},
	}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.True(t, strings.HasPrefix(cfg.Host, "https://127.0.0.1:"))
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	admin, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	policy := admission.SchemeGroupVersion.WithKind("ValidatingAdmissionPolicy")
	_, err = admin.RESTMapper().RESTMapping(policy.GroupKind(), policy.Version)
	if meta.IsNoMatchError(err) {
		t.Skip("overlay policies require admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy")
	}
	require.NoError(t, err)
	const ns = "jellyfin-alice"
	for _, n := range []string{"os-framework", ns} {
		require.NoError(t, admin.Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}))
	}
	for _, obj := range objects {
		require.NoError(t, admin.Create(ctx, obj), obj.GetName())
	}
	sa := rest.CopyConfig(cfg)
	sa.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:os-framework:app-admission"}
	wh, err := New(sa)
	require.NoError(t, err)
	kube := wh.kubeClient
	pod := createOverlayDeploymentFixture(t, ctx, admin, ns)
	applications := versioned.NewForConfigOrDie(cfg).AppV1alpha1().Applications()
	a := &app.Application{ObjectMeta: metav1.ObjectMeta{Name: ns + "-jellyfin", Finalizers: []string{"test.olares.io/retain"}}}
	a.Spec.Name, a.Spec.Owner, a.Spec.Namespace, a.Spec.Appid = "jellyfin", "alice", ns, "demo"
	a.Spec.Settings = map[string]string{"enableOverlayGateway": "true", "other": "unchanged"}
	a, err = applications.Create(ctx, a, metav1.CreateOptions{})
	require.NoError(t, err)
	writer := wh.dynamicClient.AppV1alpha1().Applications()
	leases := kube.CoordinationV1().Leases(maclease.Namespace)

	// The same finalizer update must fail until the framework release binds the roles.
	probe := a.DeepCopy()
	probe.Finalizers = append(probe.Finalizers, overlayMACFinalizer)
	_, err = writer.Update(ctx, probe, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}})
	require.True(t, apierrors.IsForbidden(err), "%v", err)
	_, err = leases.Get(ctx, maclease.Name("02:00:00:00:00:01"), metav1.GetOptions{})
	require.True(t, apierrors.IsForbidden(err), "%v", err)
	for _, obj := range grants {
		require.NoError(t, admin.Create(ctx, obj), obj.GetName())
	}

	// Wait for both admission policies to reject out-of-scope writes.
	unrelated := &coord.Lease{ObjectMeta: metav1.ObjectMeta{Name: "leader", Namespace: maclease.Namespace}}
	require.Eventually(t, func() bool {
		_, err := leases.Create(ctx, unrelated, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
		return apierrors.IsForbidden(err) && strings.Contains(err.Error(), overlayLeasePolicy)
	}, 10*time.Second, 100*time.Millisecond)
	probe.Spec.Owner = "other"
	require.Eventually(t, func() bool {
		_, err := writer.Update(ctx, probe, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}})
		return apierrors.IsForbidden(err) && strings.Contains(err.Error(), overlayAppPolicy)
	}, 10*time.Second, 100*time.Millisecond)

	// A fresh application may have no finalizers, but already carries Helm metadata.
	fresh := a.DeepCopy()
	fresh.ObjectMeta = metav1.ObjectMeta{
		Name:        "player-alice-player",
		Labels:      map[string]string{"app": "player"},
		Annotations: map[string]string{"meta.helm.sh/release-name": "player"},
	}
	fresh.Spec.Name, fresh.Spec.Namespace = "player", "player-alice"
	fresh, err = applications.Create(ctx, fresh, metav1.CreateOptions{})
	require.NoError(t, err)
	require.NoError(t, wh.ensureOverlayMACFinalizer(ctx, fresh.Name, fresh.UID))
	latest, err := applications.Get(ctx, fresh.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, []string{overlayMACFinalizer}, latest.Finalizers)
	require.Equal(t, fresh.Labels, latest.Labels)
	require.Equal(t, fresh.Annotations, latest.Annotations)
	require.Equal(t, fresh.Spec, latest.Spec)

	var reserved string
	for attempt := 0; attempt < 2; attempt++ {
		p := pod.DeepCopy()
		_, err = wh.CreateMacvlanInitPatchWithContext(ctx, macvlanBypassAdmissionRequest(t, p), p)
		require.NoError(t, err)
		require.NoError(t, wh.ValidateMacvlanAnnotation(ctx, p, ns, false))
		mac, err := wh.boundOverlayMAC(ctx, p)
		require.NoError(t, err)
		if attempt == 0 {
			reserved = mac
		}
		require.Equal(t, reserved, mac)
		require.Equal(t, platformMacvlanSelection(mac), p.Annotations[multusNetworksAnnotation])
		require.NoError(t, maclease.Validate(ctx, kube, p, a.UID, mac))
		l, err := leases.Get(ctx, maclease.Name(mac), metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, ptr.To(ns+"/"+p.Name), l.Spec.HolderIdentity)
		_, err = kube.CoordinationV1().Leases(ns).Get(ctx, l.Name, metav1.GetOptions{})
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		l.Labels[maclease.ApplicationUIDLabel] = "other"
		_, err = leases.Update(ctx, l, metav1.UpdateOptions{})
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		require.True(t, apierrors.IsForbidden(leases.Delete(ctx, l.Name, metav1.DeleteOptions{})))
	}
	current, err := applications.Get(ctx, a.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, append(a.Finalizers, overlayMACFinalizer), current.Finalizers)
	require.NotEmpty(t, current.Spec.Settings[overlayMACByInstanceSetting])
	for name, mutate := range map[string]func(*app.Application){
		"change owner":       func(x *app.Application) { x.Spec.Owner = "bob" },
		"disable gateway":    func(x *app.Application) { x.Spec.Settings["enableOverlayGateway"] = "false" },
		"remove setting":     func(x *app.Application) { delete(x.Spec.Settings, "other") },
		"add setting":        func(x *app.Application) { x.Spec.Settings["new"] = "value" },
		"remove index":       func(x *app.Application) { delete(x.Spec.Settings, overlayMACByInstanceSetting) },
		"change annotations": func(x *app.Application) { x.Annotations = map[string]string{"unsafe": "true"} },
		"change labels":      func(x *app.Application) { x.Labels = map[string]string{"unsafe": "true"} },
		"drop finalizer":     func(x *app.Application) { x.Finalizers = []string{overlayMACFinalizer} },
	} {
		change := current.DeepCopy()
		mutate(change)
		_, err = writer.Update(ctx, change, metav1.UpdateOptions{})
		require.True(t, apierrors.IsForbidden(err), "%s: %v", name, err)
	}

	current.Spec.Settings["enableOverlayGateway"] = "false"
	current, err = applications.Update(ctx, current, metav1.UpdateOptions{})
	require.NoError(t, err)
	enabled, err := wh.ShouldInjectMacvlanInit(ctx, pod, ns)
	require.NoError(t, err)
	require.False(t, enabled)
	change := current.DeepCopy()
	change.Spec.Settings[overlayMACByInstanceSetting] = "{}"
	_, err = writer.Update(ctx, change, metav1.UpdateOptions{})
	require.True(t, apierrors.IsForbidden(err), "%v", err)

	current.Spec.Settings["enableOverlayGateway"] = "true"
	_, err = applications.Update(ctx, current, metav1.UpdateOptions{})
	require.NoError(t, err)
	_, err = wh.CreateMacvlanInitPatchWithContext(ctx, macvlanBypassAdmissionRequest(t, pod), pod)
	require.NoError(t, err)
	require.NoError(t, wh.ValidateMacvlanAnnotation(ctx, pod, ns, false))
	require.Equal(t, platformMacvlanSelection(reserved), pod.Annotations[multusNetworksAnnotation])
}

func createOverlayDeploymentFixture(t *testing.T, ctx context.Context, admin client.Client, ns string) *core.Pod {
	t.Helper()
	labels := map[string]string{
		constants.ApplicationNameLabel:        "jellyfin",
		constants.ApplicationOwnerLabel:       "alice",
		constants.ApplicationMacvlanInitLabel: "true",
	}
	pod := macvlanPod()
	pod.Spec.Containers[0].Image = "example.invalid/jellyfin"
	pod.Labels, pod.Namespace = labels, ns
	d := &apps.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "jellyfin", Namespace: ns},
		Spec: apps.DeploymentSpec{
			Strategy: apps.DeploymentStrategy{Type: apps.RecreateDeploymentStrategyType},
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: core.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: pod.Spec},
		},
	}
	require.NoError(t, admin.Create(ctx, d))
	rs := &apps.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "jellyfin-rs", Namespace: ns,
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))},
		},
		Spec: apps.ReplicaSetSpec{Selector: d.Spec.Selector, Template: d.Spec.Template},
	}
	require.NoError(t, admin.Create(ctx, rs))
	pod.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet"))}
	return pod
}
