package trafficpolicy

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/stretchr/testify/require"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func exerciseDelivery(t *testing.T, cfg *rest.Config, retry func() error) {
	t.Helper()
	ctx := t.Context()
	t.Setenv(platform.RequiredEnv, "true")
	as := func(name string, groups ...string) *rest.Config {
		c := rest.CopyConfig(cfg)
		c.Impersonate = rest.ImpersonationConfig{UserName: name, Groups: groups}
		c.QPS = 100
		c.Burst = 100
		return c
	}
	dc := func(c *rest.Config) dynamic.Interface {
		d, err := dynamic.NewForConfig(c)
		require.NoError(t, err)
		return d
	}
	controller := as(controllerUser)
	writer := dc(controller)
	kube, err := kubernetes.NewForConfig(controller)
	require.NoError(t, err)
	api := writer.Resource(platform.Resource)
	_, err = api.Get(ctx, "platform", meta.GetOptions{})
	require.True(t, apierrors.IsNotFound(err), "installer created platform policy: %v", err)
	_, err = kube.CoreV1().ConfigMaps("kube-system").Get(ctx, "unapproved", meta.GetOptions{})
	require.True(t, apierrors.IsForbidden(err))
	_, err = kube.CoreV1().ConfigMaps("default").Get(ctx, platform.SeedPrefix+"root", meta.GetOptions{})
	require.True(t, apierrors.IsForbidden(err))
	_, err = platform.Open(ctx, kube, writer)
	require.NoError(t, err)
	root, err := api.Get(ctx, "platform", meta.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, int64(1), root.GetGeneration())
	require.NoError(t, platform.Read(ctx, controller))
	reader := dc(as("auditor", "olares:traffic-readers"))
	_, err = reader.Resource(platform.Resource).Get(ctx, "platform", meta.GetOptions{})
	require.NoError(t, err)
	_, err = reader.Resource(platform.Resource).Update(ctx, root.DeepCopy(), meta.UpdateOptions{})
	require.True(t, apierrors.IsForbidden(err))
	// Simulate the legacy high-privilege application SA in this isolated API server.
	privileged := as("system:serviceaccount:os-framework:os-internal", "system:masters")
	app := kubernetes.NewForConfigOrDie(privileged)
	_, err = dc(privileged).Resource(platform.Resource).Update(ctx, root.DeepCopy(), meta.UpdateOptions{})
	require.ErrorContains(t, err, "olares-platform-traffic-policy")
	deployments := app.AppsV1().Deployments("kube-system")
	dep, err := deployments.Get(ctx, controllerName, meta.GetOptions{})
	require.NoError(t, err)
	dep.Spec.Template.Spec.Containers[0].Image = "invalid.local/unauthorized"
	_, err = deployments.Update(ctx, dep, meta.UpdateOptions{DryRun: []string{meta.DryRunAll}})
	require.ErrorContains(t, err, "olares-traffic-writer-deployment")
	_, err = app.CoreV1().Pods("kube-system").Create(ctx, &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "unauthorized"}, Spec: core.PodSpec{ServiceAccountName: controllerName, Containers: []core.Container{{Name: "fixture", Image: "invalid.local/fixture"}}}}, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
	require.ErrorContains(t, err, "olares-traffic-writer-pods")
	_, err = app.CoreV1().ServiceAccounts("kube-system").CreateToken(ctx, controllerName, &auth.TokenRequest{}, meta.CreateOptions{})
	require.ErrorContains(t, err, "olares-traffic-writer-tokens")
	checkVersionedReceipt(t, cfg, writer, kube)
	require.NoError(t, clearDelivery(ctx, cfg, kubernetes.NewForConfigOrDie(cfg)))
	require.NoError(t, retry())
	_, err = kube.CoreV1().ConfigMaps("kube-system").Get(ctx, platform.SeedPrefix+"root", meta.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))
	store, err := platform.Open(ctx, kube, writer)
	require.NoError(t, err)
	current, err := api.Get(ctx, "platform", meta.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, root.GetUID(), current.GetUID())
	require.Equal(t, root.GetResourceVersion(), current.GetResourceVersion())

	svc := writer.Resource(platform.ServiceResource)
	part, err := svc.Get(ctx, "secrets-v1", meta.GetOptions{})
	require.NoError(t, err)
	_, err = svc.Update(ctx, part, meta.UpdateOptions{})
	require.Error(t, err)
	candidate := resource(part.GetAPIVersion(), part.GetKind(), "secrets-v2", object{"spec": part.Object["spec"]})
	candidate.SetAnnotations(map[string]string{platform.Binding: root.GetAnnotations()[platform.Binding], platform.Publisher: "publisher"})
	spec := candidate.Object["spec"].(object)
	receivers := spec["rules"].(object)["receiverHTTP"].(object)
	receivers["desktop-settings"] = receivers["desktop-settings"].([]any)[:1]
	_, err = dc(as("publisher", "olares:traffic-publishers:files")).Resource(platform.ServiceResource).Create(ctx, candidate, meta.CreateOptions{})
	require.Error(t, err)
	published, err := dc(as("publisher", "olares:traffic-publishers:secrets")).Resource(platform.ServiceResource).Create(ctx, candidate, meta.CreateOptions{})
	require.NoError(t, err)
	before := root.Object["spec"].(object)
	next := root.DeepCopy().Object["spec"].(object)
	digest, err := bundle.ServiceDigest(spec)
	require.NoError(t, err)
	for _, raw := range next["services"].([]any) {
		row := raw.(object)
		if row["service"] == "secrets" {
			row["name"] = published.GetName()
			row["uid"] = string(published.GetUID())
			row["digest"] = digest
		}
	}
	// A new dedicated receiver needs a scoped publisher, a switch and an
	// independent reviewer, but no change to the installed controller.
	extra := resource(part.GetAPIVersion(), part.GetKind(), "svc-reports-v1", object{"spec": object{"service": "svc-reports", "rules": object{"http": object{
		"namespace": "os-platform", "port": int64(8123), "grants": []any{object{"name": "summary", "namespace": "os-framework", "source": "svc-reader", "method": "GET", "path": "/v1/summary"}},
	}}}})
	extra.SetAnnotations(map[string]string{platform.Binding: root.GetAnnotations()[platform.Binding], platform.Publisher: "reports"})
	_, err = dc(as("reports", "olares:traffic-service-publishers")).Resource(platform.ServiceResource).Create(ctx, extra, meta.CreateOptions{})
	require.Error(t, err)
	saved, err := dc(as("reports", "olares:traffic-service-publishers", "olares:traffic-publishers:svc-reports")).Resource(platform.ServiceResource).Create(ctx, extra, meta.CreateOptions{})
	require.NoError(t, err)
	require.Equal(t, extra.Object["spec"], saved.Object["spec"])
	require.False(t, rules.HasReceiver("svc-reports"))
	extraDigest, err := bundle.ServiceDigest(saved.Object["spec"].(object))
	require.NoError(t, err)
	next["services"] = append(next["services"].([]any), object{"service": "svc-reports", "name": saved.GetName(), "uid": string(saved.GetUID()), "digest": extraDigest})
	from, err := bundle.RootDigest(before)
	require.NoError(t, err)
	to, err := bundle.RootDigest(next)
	require.NoError(t, err)
	admin := dc(as("operator", "olares:platform-traffic-admins"))
	bad := root.DeepCopy()
	bad.Object["spec"] = next
	_, err = admin.Resource(platform.Resource).Update(ctx, bad, meta.UpdateOptions{})
	require.Error(t, err)
	req := resource(root.GetAPIVersion(), "PlatformTrafficChange", "test-switch", object{"spec": object{
		"action": "Switch", "requester": "operator", "installation": root.GetAnnotations()[platform.Binding], "root": string(root.GetUID()), "generation": root.GetGeneration(), "previous": from, "digest": to, "selection": next,
	}})
	req, err = admin.Resource(platform.ChangeResource).Create(ctx, req, meta.CreateOptions{})
	require.NoError(t, err)
	approve := func(actor string) error {
		req.SetAnnotations(map[string]string{platform.Reviewer: actor})
		_, err := dc(as(actor, "olares:traffic-reviewers")).Resource(platform.ChangeResource).Update(ctx, req, meta.UpdateOptions{})
		return err
	}
	require.Error(t, approve("operator"))
	require.NoError(t, approve("reviewer"))
	a := root.GetAnnotations()
	a[platform.Pending] = req.GetName()
	root.SetAnnotations(a)
	_, err = admin.Resource(platform.Resource).Update(ctx, root, meta.UpdateOptions{})
	require.NoError(t, err)
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- store.Run(run) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("store failed to stop")
		}
	}()
	require.Eventually(t, func() bool {
		o, e := api.Get(ctx, "platform", meta.GetOptions{})
		if e != nil {
			return false
		}
		loaded, _, _ := unstructured.NestedString(o.Object, "status", "loadedDigest")
		return o.GetGeneration() == 2 && loaded == to && o.GetAnnotations()[platform.DecisionUID] == string(req.GetUID())
	}, 20*time.Second, 200*time.Millisecond)
	require.NoError(t, platform.Read(ctx, controller))
	calls := rules.ProtectedCalls("svc-reports")
	require.Len(t, calls, 1)
	require.Equal(t, "os-framework/svc-reader", calls[0].Caller)
	require.Equal(t, "/v1/summary", calls[0].Path)
	require.Len(t, rules.Operations("desktop-settings"), 1)
}

func checkVersionedReceipt(t *testing.T, cfg *rest.Config, writer dynamic.Interface, kube kubernetes.Interface) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	admin := kubernetes.NewForConfigOrDie(cfg)
	_, err := admin.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "user-space-test"}}, meta.CreateOptions{})
	require.NoError(t, err)
	dep := admin.AppsV1().Deployments("kube-system")
	current, err := dep.Get(ctx, controllerName, meta.GetOptions{})
	require.NoError(t, err)
	current.Status.ObservedGeneration = current.Generation
	current.Status.UpdatedReplicas = 1
	current.Status.ReadyReplicas = 1
	current.Status.Replicas = 1
	_, err = dep.UpdateStatus(ctx, current, meta.UpdateOptions{})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() {
		done <- observation.Run(ctx, kube, writer, func(context.Context, string, string) error { return nil })
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("observer failed to drain")
		}
	}()
	require.NoError(t, observation.Wait(ctx, admin, "tenant-workloads", "user-space-test"))
}

func checkDeliveryLimits(t *testing.T, cfg *rest.Config) {
	ctx := t.Context()
	api := kubernetes.NewForConfigOrDie(cfg).CoreV1().ConfigMaps("default")
	for _, tc := range []struct {
		text, extra int
		allowed     bool
	}{
		{bundle.MaxSpecBytes - 1, 0, true}, {bundle.MaxSpecBytes, 0, true}, {bundle.MaxSpecBytes + 1, 0, false},
		{bundle.MaxSpecBytes - 1, 1, true}, {bundle.MaxSpecBytes, 1, false},
	} {
		cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{GenerateName: "capacity-"}, Data: map[string]string{platform.SeedKey: string(bytes.Repeat([]byte{' '}, tc.text))}}
		if tc.extra > 0 {
			cm.BinaryData = map[string][]byte{"other": make([]byte, tc.extra)}
		}
		live, err := api.Create(ctx, cm, meta.CreateOptions{})
		if !tc.allowed {
			require.True(t, apierrors.IsInvalid(err), "accepted oversized ConfigMap or unexpected error: %v", err)
			continue
		}
		require.NoError(t, err)
		stored, err := api.Get(ctx, live.Name, meta.GetOptions{})
		require.NoError(t, err)
		require.Len(t, stored.Data[platform.SeedKey], tc.text)
		require.Len(t, stored.BinaryData["other"], tc.extra)
	}
}
