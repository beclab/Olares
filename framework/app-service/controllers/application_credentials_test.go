package controllers

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSyncCredentialsFollowsInstallRecord(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, appv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	requests := []appcfg.CredentialRequest{{Name: "video", Kind: "cookie", Sites: []string{"youtube.com"}, Reason: map[string]string{"en-US": "Download"}}}
	record := func(owner string, cfg appcfg.ApplicationConfig) *appv1alpha1.ApplicationManager {
		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		am := &appv1alpha1.ApplicationManager{ObjectMeta: metav1.ObjectMeta{Name: "player-alice-player"}}
		am.Spec.AppName, am.Spec.AppNamespace, am.Spec.AppOwner, am.Spec.Config = "player", "player-alice", owner, string(raw)
		return am
	}
	declared := appcfg.ApplicationConfig{ServiceAccountName: ptr.To("player"), Credentials: requests}
	want := &appv1alpha1.CredentialAccess{ServiceAccount: "player", Owner: "alice", Installation: "ns-uid", Requests: requests}
	reinstalled := want.DeepCopy()
	reinstalled.Installation = "earlier"
	stale := &appv1alpha1.CredentialAccess{ServiceAccount: "old", Owner: "alice", Installation: "ns-uid", Requests: requests}
	shared := declared
	shared.APIVersion, shared.Shared = appcfg.V3, true

	for name, tc := range map[string]struct {
		record        *appv1alpha1.ApplicationManager
		current, want *appv1alpha1.CredentialAccess
	}{
		"publish":     {record("alice", declared), nil, want},
		"replace":     {record("alice", declared), stale, want},
		"reinstall":   {record("alice", declared), reinstalled, want},
		"withdraw":    {record("alice", appcfg.ApplicationConfig{ServiceAccountName: ptr.To("player")}), want, nil},
		"no account":  {record("alice", appcfg.ApplicationConfig{Credentials: requests}), want, nil},
		"no record":   {nil, want, nil},
		"shared":      {record("alice", shared), nil, &appv1alpha1.CredentialAccess{ServiceAccount: "player", Owner: "alice", Installation: "ns-uid", Shared: true, Requests: requests}},
		"label owner": {record("bob", declared), nil, &appv1alpha1.CredentialAccess{ServiceAccount: "player", Owner: "bob", Installation: "ns-uid", Requests: requests}},
	} {
		t.Run(name, func(t *testing.T) {
			app := &appv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "player-alice-player"}}
			app.Spec.Name, app.Spec.Namespace, app.Spec.Owner, app.Spec.Credentials = "player", "player-alice", "alice", tc.current
			b := fake.NewClientBuilder().WithScheme(scheme).WithObjects(app, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "player-alice", UID: "ns-uid"}})
			if tc.record != nil {
				b.WithObjects(tc.record)
			}
			r := &ApplicationReconciler{Client: b.Build()}
			require.NoError(t, r.Get(t.Context(), client.ObjectKeyFromObject(app), app))
			require.NoError(t, r.syncCredentials(t.Context(), app))
			var got appv1alpha1.Application
			require.NoError(t, r.Get(t.Context(), client.ObjectKeyFromObject(app), &got))
			require.Equal(t, tc.want, got.Spec.Credentials)
		})
	}
}
