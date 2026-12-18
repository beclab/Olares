package webhook

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	reg "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/version"
	fakediscovery "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestAccessBootstrap(t *testing.T) {
	c := fake.NewClientset()
	discovery := c.Discovery().(*fakediscovery.FakeDiscovery)
	discovery.FakedServerVersion = &version.Info{GitVersion: "v1.33.0"}
	ctx := t.Context()
	writers := access.WriterGuard{}
	meta := func(n string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: n, Namespace: access.Namespace, UID: types.UID(n + "-id")}
	}
	for _, r := range access.WriterRoles() {
		sa, err := c.CoreV1().ServiceAccounts(access.Namespace).Create(ctx, &core.ServiceAccount{ObjectMeta: meta(r.Name)}, metav1.CreateOptions{})
		require.NoError(t, err)
		writers[sa.Name] = sa.UID
	}
	require.NoError(t, c.Tracker().Add(&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: access.Namespace, UID: "ns-id"}}))
	wh := Webhook{kubeClient: c, caFile: filepath.Join(t.TempDir(), "ca.crt")}
	require.NoError(t, os.WriteFile(wh.caFile, []byte("ca"), 0600))
	register := func(pin string) error {
		t.Setenv("TRAFFIC_GUARD_UID", pin)
		return wh.Register(ctx)
	}
	const uid = "ns-id"
	require.Error(t, register("wrong"))
	require.NoError(t, register(uid))
	require.NoError(t, register(uid))
	client := c.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	obj, err := client.Get(ctx, "access-guard", metav1.GetOptions{})
	require.NoError(t, err)
	require.Len(t, obj.Webhooks, 1)
	for name, id := range writers {
		require.Equal(t, string(id), obj.Annotations[access.Group+"/"+name])
	}
	registry := access.Registry{Client: c}
	for name, change := range map[string]func(*reg.ValidatingWebhook){
		"rules":   func(w *reg.ValidatingWebhook) { w.Rules = nil },
		"status":  func(w *reg.ValidatingWebhook) { w.Rules[0].Resources = w.Rules[0].Resources[:5] },
		"ignore":  func(w *reg.ValidatingWebhook) { *w.FailurePolicy = reg.Ignore },
		"ca":      func(w *reg.ValidatingWebhook) { w.ClientConfig.CABundle = []byte("unexpected") },
		"service": func(w *reg.ValidatingWebhook) { w.ClientConfig.Service.Name = "other" },
		"selector": func(w *reg.ValidatingWebhook) {
			w.ObjectSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"skip": "true"}}
		},
		"conditions": func(w *reg.ValidatingWebhook) {
			w.MatchConditions = []reg.MatchCondition{{Name: "bypass", Expression: "false"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			live, e := client.Get(ctx, access.GuardName, metav1.GetOptions{})
			require.NoError(t, e)
			change(&live.Webhooks[0])
			_, e = client.Update(ctx, live, metav1.UpdateOptions{})
			require.NoError(t, e)
			_, e = registry.Guarded(ctx, uid)
			require.Error(t, e)
			require.NoError(t, wh.registerAccess(ctx, []byte("ca"), uid))
			_, e = registry.Guarded(ctx, uid)
			require.NoError(t, e)
		})
	}
	require.NoError(t, os.WriteFile(wh.caFile, []byte("rotated"), 0600))
	require.NoError(t, register(uid))
	_, err = registry.Guarded(ctx, uid)
	require.NoError(t, err)
	obj, err = client.Get(ctx, "access-guard", metav1.GetOptions{})
	require.NoError(t, err)
	require.Len(t, obj.Webhooks, 1)
	require.Equal(t, []byte("rotated"), obj.Webhooks[0].ClientConfig.CABundle)
	obj.Annotations = nil
	_, err = client.Update(ctx, obj, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.ErrorContains(t, register(uid), "foreign")
	require.NoError(t, c.CoreV1().ServiceAccounts(access.Namespace).Delete(ctx, access.Executor, metav1.DeleteOptions{}))
	require.ErrorContains(t, register(uid), "writer")
	discovery.FakedServerVersion.GitVersion = "v1.24.0"
	require.ErrorContains(t, register(uid), "match conditions")
}
