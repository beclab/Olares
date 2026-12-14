package trafficpolicy

import (
	"context"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"github.com/stretchr/testify/require"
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
}
