package trafficpolicy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type handoffClient struct {
	client.Client
	t     *testing.T
	fault string
}

func (h handoffClient) Patch(ctx context.Context, o client.Object, p client.Patch, opts ...client.PatchOption) error {
	if err := h.Client.Patch(ctx, o, p, opts...); err != nil {
		return err
	}
	raw := o.GetAnnotations()["access.olares.io/handoff-request"]
	require.Len(h.t, strings.Split(raw, "/"), 6)
	require.True(h.t, strings.HasPrefix(raw, "current/"))
	if h.fault == "missing" {
		return nil
	}
	if h.fault == "stale" {
		raw = "old"
	}
	uid := "install"
	if h.fault == "foreign" {
		uid = "wrong"
	}
	if h.fault == "replaced" {
		o.GetAnnotations()["revision"] = "next"
		require.NoError(h.t, h.Client.Update(ctx, o))
	}
	stamp := time.Now()
	if h.fault == "expired" {
		stamp = stamp.Add(-time.Minute)
	}
	answer := fmt.Sprintf("%x/%s", sha256.Sum256([]byte(raw)), stamp.UTC().Format(time.RFC3339))
	return h.Client.Create(ctx, &admission.ValidatingWebhookConfiguration{ObjectMeta: meta.ObjectMeta{Name: "access-guard", UID: "guard", Annotations: map[string]string{
		"access.olares.io/installation": uid, "access.olares.io/handoff-ready": answer,
	}}})
}

func TestWaitForCurrentHandoff(t *testing.T) {
	for _, fault := range []string{"", "missing", "stale", "foreign", "replaced", "expired"} {
		t.Run("response-"+fault, func(t *testing.T) {
			cm := handoffStatus()
			c := handoffClient{fake.NewClientBuilder().WithObjects(cm).Build(), t, fault}
			require.Error(t, WaitForTenantUpgrade(t.Context(), c, "alice", ""))
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			err := WaitForTenantUpgrade(ctx, c, "alice", "user-uid")
			if fault == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func handoffStatus() *core.ConfigMap {
	return &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "traffic-policy-status", Namespace: Namespace, UID: "receipt",
		Annotations: map[string]string{installation: "install", "revision": "current", "access.olares.io/helm-complete": "current"}}}
}

func installerObjects() (*unstructured.Unstructured, *core.Namespace, *core.Namespace) {
	account := &unstructured.Unstructured{}
	account.SetAPIVersion("iam.kubesphere.io/v1alpha2")
	account.SetKind("User")
	account.SetName("alice")
	account.SetUID("alice-id")
	account.SetAnnotations(map[string]string{"meta.helm.sh/release-name": "account", "meta.helm.sh/release-namespace": "default", "bytetrade.io/owner-role": "owner"})
	ns := func(name, kind string) *core.Namespace {
		return &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name, UID: types.UID(name),
			Labels:      map[string]string{"bytetrade.io/ns-type": kind, "bytetrade.io/ns-owner": "alice"},
			Annotations: map[string]string{"meta.helm.sh/release-name": "settings", "meta.helm.sh/release-namespace": "default", "kubesphere.io/creator": "alice"}},
			Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	}
	return account, ns("user-space-alice", "user-space"), ns("user-system-alice", "user-internal")
}

func TestInitialTenantBindingAndHandoff(t *testing.T) {
	ctx := t.Context()
	r := &Rollout{uid: "install", receiptUID: "receipt", revision: "current"}
	account, space, internal := installerObjects()
	cm := handoffStatus()
	base := fake.NewClientBuilder().WithObjects(account, space, internal, cm).Build()
	c := handoffClient{Client: base, t: t}
	require.Error(t, r.WaitForFirstTenant(ctx, c, "alice"))
	require.NoError(t, BindFirstTenant(ctx, base, "alice"))
	require.NoError(t, BindFirstTenant(ctx, base, "alice"))
	for _, ns := range []*core.Namespace{space, internal} {
		require.NoError(t, base.Get(ctx, client.ObjectKeyFromObject(ns), ns))
		require.Equal(t, "alice-id", ns.Labels[tenantUID])
	}
	require.Error(t, r.WaitForFirstTenant(ctx, c, "bob"))
	require.Error(t, r.WaitForFirstTenant(ctx, c, ""))
	require.Error(t, (&Rollout{uid: "other", receiptUID: "receipt", revision: "current"}).WaitForFirstTenant(ctx, c, "alice"))
	require.Error(t, (&Rollout{uid: "install", receiptUID: "old-receipt", revision: "current"}).WaitForFirstTenant(ctx, c, "alice"))
	require.NoError(t, r.WaitForFirstTenant(ctx, c, "alice"))
	require.NoError(t, base.Get(ctx, client.ObjectKeyFromObject(cm), cm))
	require.True(t, strings.HasSuffix(cm.Annotations["access.olares.io/handoff-request"], "/install/alice/alice-id"))
}

func TestTenantBindingRejectsConflictsAndResumes(t *testing.T) {
	ctx := t.Context()
	for _, fault := range []string{"owner", "account", "release", "type", "recreated", "partial"} {
		t.Run(fault, func(t *testing.T) {
			account, space, internal := installerObjects()
			switch fault {
			case "owner":
				internal.Labels["bytetrade.io/ns-owner"] = "bob"
			case "account":
				account.SetAnnotations(nil)
			case "release":
				internal.Annotations["meta.helm.sh/release-name"] = "other"
			case "type":
				internal.Labels["bytetrade.io/ns-type"] = "user-space"
			case "recreated":
				internal.Labels[tenantUID] = "old-id"
			case "partial":
				internal.Labels[tenantUID] = "alice-id"
			}
			c := fake.NewClientBuilder().WithObjects(account, space, internal).Build()
			err := BindFirstTenant(ctx, c, "alice")
			require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(space), space))
			if fault == "partial" {
				require.NoError(t, err)
				require.Equal(t, "alice-id", space.Labels[tenantUID])
			} else {
				require.Error(t, err)
				require.Empty(t, space.Labels[tenantUID])
			}
		})
	}
	account, space, internal := installerObjects()
	c := fake.NewClientBuilder().WithObjects(account, space, internal).Build()
	launcher := &apps.StatefulSet{ObjectMeta: meta.ObjectMeta{UID: "bfl-id", Namespace: space.Name, Name: "bfl", Annotations: map[string]string{
		"username": "alice", "meta.helm.sh/release-name": "launcher-alice", "meta.helm.sh/release-namespace": space.Name}}}
	require.Error(t, BindUpgradeTenant(ctx, c, "alice", "wrong", launcher))
	require.Error(t, BindUpgradeTenant(ctx, c, "alice", "alice-id", nil))
	require.NoError(t, BindUpgradeTenant(ctx, c, "alice", "alice-id", launcher))
}

func TestOnlyMiddlewareMayPrecedeHelmCompletion(t *testing.T) {
	cm := handoffStatus()
	delete(cm.Annotations, "access.olares.io/helm-complete")
	c := handoffClient{Client: fake.NewClientBuilder().WithObjects(cm).Build(), t: t}
	r := &Rollout{uid: "install", receiptUID: "receipt", revision: "current"}
	require.Error(t, WaitForTenantUpgrade(t.Context(), c, "alice", "alice-id"))
	require.NoError(t, r.WaitForMiddleware(t.Context(), c))
	require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(cm), cm))
	require.True(t, strings.HasSuffix(cm.Annotations["access.olares.io/handoff-request"], "/middleware//"))
}
