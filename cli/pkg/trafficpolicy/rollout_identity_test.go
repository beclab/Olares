package trafficpolicy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/beclab/Olares/cli/pkg/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart/loader"
	admission "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRolloutIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	k := kubefake.NewSimpleClientset(
		&apps.DaemonSet{ObjectMeta: meta.ObjectMeta{Name: "calico-node", Namespace: "kube-system"}, Status: apps.DaemonSetStatus{NumberReady: 1, DesiredNumberScheduled: 1}},
		&apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: "coredns", Namespace: "kube-system"}, Status: apps.DeploymentStatus{AvailableReplicas: 1}},
	)
	// Preserve the API server's distinct namespace and service account identities.
	k.PrependReactor("create", "*", func(a ktesting.Action) (bool, runtime.Object, error) {
		o := a.(ktesting.CreateAction).GetObject()
		switch v := o.(type) {
		case *core.Namespace:
			v.UID = "installation-a"
		case *core.ServiceAccount:
			v.UID = "account-a"
		case *auth.SelfSubjectReview:
			v.Status.UserInfo = auth.UserInfo{Username: "installer", UID: "installer-id"}
			return true, v, nil
		}
		return false, nil, nil
	})
	if err := WaitPrerequisites(ctx, k); err != nil {
		t.Fatal(err)
	}
	const wizard = "../../../build/base-package/wizard/config"
	ch, err := loader.Load(wizard + "/" + Chart)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(ctx, k, "beclab/app-service:latest"); err == nil {
		t.Fatal("controller accepted an unpinned image")
	}
	image := "beclab/app-service@" + ch.Metadata.AppVersion
	r, err := Prepare(ctx, k, image)
	if err != nil {
		t.Fatal(err)
	}
	vals := r.Values()
	require.Equal(t, map[string]any{"helmInstaller": "installer|installer-id"}, vals)
	require.Empty(t, r.revision)
	require.Error(t, r.Complete(ctx, k))
	vals["installationUID"] = "stale"
	vals["accountUID"] = "stale-account"
	vals["revision"] = "stale-revision"
	renderRelease(t, wizard, nil, Chart, Namespace, vals, false, "missing or terminating traffic namespace")
	ns := meshtest.ControllerNamespace(string(r.uid), string(r.account))
	sa := meshtest.Account(string(r.uid), string(r.account))
	objects := []runtime.Object{ns, sa}
	ns.Object["metadata"].(map[string]any)["deletionTimestamp"] = "2026-01-01T00:00:00Z"
	renderRelease(t, wizard, objects, Chart, Namespace, vals, true, "missing or terminating traffic namespace")
	delete(ns.Object["metadata"].(map[string]any), "deletionTimestamp")
	sa.SetUID("")
	renderRelease(t, wizard, objects, Chart, Namespace, vals, false, "missing or invalid traffic executor")
	sa.SetUID("replaced")
	renderRelease(t, wizard, objects, Chart, Namespace, vals, false, "missing or replaced traffic executor")
	renderRelease(t, wizard, objects, Chart, Namespace, vals, true, "missing or replaced traffic executor")
	sa.SetUID(r.account)
	ns.SetUID("recreated")
	renderRelease(t, wizard, objects, Chart, Namespace, vals, false, "belongs to another installation")
	ns.SetUID(r.uid)
	upgrade := renderRelease(t, wizard, objects, Chart, Namespace, vals, true, "")
	upgrade.require(t, "controller.yaml", "installation-a", "account-a")
	require.NotContains(t, upgrade["controller.yaml"], "stale-")
	vals = r.Values()
	release := renderRelease(t, wizard, objects, Chart, Namespace, vals, false, "")
	var cm core.ConfigMap
	require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(release.object(t, "controller.yaml", "ConfigMap", "traffic-policy-status").Object, &cm))
	cm.UID = "receipt-a"
	cm.Annotations["meta.helm.sh/release-name"] = Chart
	cm.Annotations["meta.helm.sh/release-namespace"] = Namespace
	require.Equal(t, "1", cm.Annotations["revision"])
	require.NotEqual(t, cm.Annotations["revision"], upgrade.object(t, "controller.yaml", "ConfigMap", "traffic-policy-status").GetAnnotations()["revision"])
	configs := k.CoreV1().ConfigMaps(Namespace)
	require.ErrorContains(t, r.Wait(ctx, k, 1), "read traffic receipt")
	for key, value := range map[string]string{
		"revision": "invalid", installation: "foreign",
		"meta.helm.sh/release-name": "other", "meta.helm.sh/release-namespace": "other",
		"access.olares.io/helm-complete": cm.Annotations["revision"],
	} {
		bad := cm.DeepCopy()
		bad.Annotations[key] = value
		_, err = configs.Create(ctx, bad, meta.CreateOptions{})
		require.NoError(t, err)
		require.ErrorContains(t, r.Wait(ctx, k, 1), "stale traffic receipt")
		require.Empty(t, r.revision)
		require.NoError(t, configs.Delete(ctx, cm.Name, meta.DeleteOptions{}))
	}
	renderRelease(t, wizard, append(objects, meshtest.Status(string(r.uid))), Chart, Namespace, vals, false, "cannot adopt an existing traffic receipt")
	_, err = configs.Create(ctx, &cm, meta.CreateOptions{})
	require.NoError(t, err)
	var d apps.Deployment
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(release.object(t, "controller.yaml", "Deployment", Name).Object, &d); err != nil {
		t.Fatal(err)
	}
	d.Annotations["meta.helm.sh/release-name"] = Chart
	d.Annotations["meta.helm.sh/release-namespace"] = Namespace
	d.Status = apps.DeploymentStatus{Replicas: 1, ReadyReplicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1}
	if _, err = k.AppsV1().Deployments(Namespace).Create(ctx, &d, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	require.ErrorContains(t, r.Wait(ctx, k, 2), "stale traffic receipt")
	require.Empty(t, r.revision)
	if err = r.Wait(ctx, k, 1); err != nil {
		t.Fatal(err)
	}
	require.Equal(t, cm.Annotations["revision"], r.revision)
	stale := *r
	stale.account = "replaced"
	if stale.ready(ctx, k) == nil {
		t.Fatal("replaced executor accepted")
	}
	next, err := Prepare(ctx, k, image)
	if err != nil {
		t.Fatal(err)
	}
	require.Equal(t, r.uid, next.uid)
	require.Equal(t, r.account, next.account)
	require.ErrorContains(t, next.Wait(ctx, k, 1), "stale traffic receipt")
	require.Empty(t, next.revision)
	require.ErrorContains(t, next.ready(ctx, k), "stale executor")
	if next.Complete(ctx, k) == nil {
		t.Fatal("marked an unrelated Helm release complete")
	}
	if err = r.Complete(ctx, k); err != nil {
		t.Fatal(err)
	}
	saved, err := configs.Get(ctx, cm.Name, meta.GetOptions{})
	if err != nil || saved.Annotations["access.olares.io/helm-complete"] != r.revision {
		t.Fatalf("missing release marker: %v", err)
	}
	// A reinstall may have the same namespace and Helm revision but never
	// the UID of the receipt that was removed with the old release.
	require.NoError(t, configs.Delete(ctx, cm.Name, meta.DeleteOptions{}))
	cm.UID = "replacement-receipt"
	_, err = configs.Create(ctx, &cm, meta.CreateOptions{})
	require.NoError(t, err)
	require.Error(t, r.Complete(ctx, k))
	newStatus, err := configs.Get(ctx, cm.Name, meta.GetOptions{})
	require.NoError(t, err)
	require.NotContains(t, newStatus.Annotations, "access.olares.io/helm-complete")
	accounts := k.CoreV1().ServiceAccounts(Namespace)
	replacement, err := accounts.Get(ctx, Name, meta.GetOptions{})
	require.NoError(t, err)
	replacement.UID = "other-account"
	_, err = accounts.Update(ctx, replacement, meta.UpdateOptions{})
	require.NoError(t, err)
	_, err = Prepare(ctx, k, image)
	require.ErrorContains(t, err, "account was replaced")
	replacement.UID = r.account
	_, err = accounts.Update(ctx, replacement, meta.UpdateOptions{})
	require.NoError(t, err)
	d.Annotations[installation] = "replaced"
	if _, err := k.AppsV1().Deployments(Namespace).Update(ctx, &d, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(ctx, k, image); err == nil {
		t.Fatal("accepted a controller from another installation")
	}
	if err := r.ready(ctx, k); err == nil {
		t.Fatal("foreign deployment reported ready")
	}
}

// Emulate the webhook acknowledging the exact request without polling a live cluster.
type rolloutHandoffClient struct{ client.Client }

func (c rolloutHandoffClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	if err := c.Client.Patch(ctx, obj, patch, opts...); err != nil {
		return err
	}
	req := obj.GetAnnotations()["access.olares.io/handoff-request"]
	var g admission.ValidatingWebhookConfiguration
	if err := c.Get(ctx, client.ObjectKey{Name: "access-guard"}, &g); err != nil {
		return err
	}
	g.Annotations["access.olares.io/handoff-ready"] = fmt.Sprintf("%x/%s", sha256.Sum256([]byte(req)), time.Now().UTC().Format(time.RFC3339))
	return c.Update(ctx, &g)
}

func TestTenantHandoffUsesCurrentInstallation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r := &Rollout{uid: "installation-a", receiptUID: "status", revision: "revision-a"}
	user := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "iam.kubesphere.io/v1alpha2", "kind": "User", "metadata": map[string]any{"name": "alice", "uid": "alice-id"}}}
	user.SetAnnotations(map[string]string{"meta.helm.sh/release-name": "account", "meta.helm.sh/release-namespace": "default", "bytetrade.io/owner-role": "owner"})
	namespace := func(name, kind string) *core.Namespace {
		return &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name, UID: types.UID(name + "-id"), Labels: map[string]string{"bytetrade.io/ns-owner": "alice", "bytetrade.io/ns-type": kind},
			Annotations: map[string]string{"meta.helm.sh/release-name": "settings", "meta.helm.sh/release-namespace": "default", "kubesphere.io/creator": "alice"}},
			Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	}
	space, system := namespace("user-space-alice", "user-space"), namespace("user-system-alice", "user-internal")
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "traffic-policy-status", Namespace: Namespace, UID: "status", Annotations: map[string]string{
		installation: string(r.uid), "revision": r.revision, "access.olares.io/helm-complete": r.revision,
	}}}
	guard := &admission.ValidatingWebhookConfiguration{ObjectMeta: meta.ObjectMeta{Name: "access-guard", Annotations: map[string]string{"access.olares.io/installation": string(r.uid)}}}
	c := fake.NewClientBuilder().WithObjects(user, space, system, cm, guard).Build()
	if r.WaitForFirstTenant(ctx, c, "alice") == nil {
		t.Fatal("unbound namespace accepted")
	}
	if err := BindFirstTenant(ctx, c, "alice"); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []*core.Namespace{space, system} {
		if err := c.Get(ctx, client.ObjectKeyFromObject(ns), ns); err != nil || ns.Labels[tenantUID] != string(user.GetUID()) {
			t.Fatalf("missing owner on %s: %v", ns.Name, err)
		}
	}
	launcher := &apps.StatefulSet{ObjectMeta: meta.ObjectMeta{Name: "bfl", Namespace: space.Name, UID: "launcher", Annotations: map[string]string{
		"username": "alice", "meta.helm.sh/release-name": "launcher-alice", "meta.helm.sh/release-namespace": space.Name,
	}}}
	if BindUpgradeTenant(ctx, c, "alice", "different-user-id", launcher) == nil {
		t.Fatal("accepted a replaced account")
	}
	if err := BindUpgradeTenant(ctx, c, "alice", user.GetUID(), launcher); err != nil {
		t.Fatal(err)
	}
	receiver := rolloutHandoffClient{c}
	if err := r.WaitForMiddleware(ctx, receiver); err != nil {
		t.Fatal(err)
	}
	if err := r.WaitForFirstTenant(ctx, receiver, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := WaitForTenantUpgrade(ctx, receiver, "alice", user.GetUID()); err != nil {
		t.Fatal(err)
	}
	r.uid = "replaced"
	if r.WaitForFirstTenant(ctx, receiver, "alice") == nil {
		t.Fatal("accepted another installation's handoff")
	}
}
