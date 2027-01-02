package controllers

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook/integrationtoken"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appfake "github.com/beclab/api/pkg/generated/clientset/versioned/fake"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSyncCredentialsFollowsInstallRecord(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, appv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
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
			_, err := r.syncCredentials(t.Context(), app)
			require.NoError(t, err)
			var got appv1alpha1.Application
			require.NoError(t, r.Get(t.Context(), client.ObjectKeyFromObject(app), &got))
			require.Equal(t, tc.want, got.Spec.Credentials)
		})
	}
}

func TestCreateApplicationCarriesCredentials(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, appv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
	requests := []appcfg.CredentialRequest{{Name: "video", Kind: "cookie", Sites: []string{"youtube.com"}, Reason: map[string]string{"en-US": "Download"}}}
	raw, err := json.Marshal(appcfg.ApplicationConfig{ServiceAccountName: ptr.To("player"), Credentials: requests})
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		config string
		fails  bool
	}{"declared": {config: string(raw)}, "unreadable record": {config: "{", fails: true}} {
		t.Run(name, func(t *testing.T) {
			am := &appv1alpha1.ApplicationManager{ObjectMeta: metav1.ObjectMeta{Name: "player-alice-player"}}
			am.Spec.AppName, am.Spec.AppNamespace, am.Spec.AppOwner, am.Spec.Config = "player", "player-alice", "alice", tc.config
			d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "player", Namespace: "player-alice", Labels: map[string]string{
				constants.ApplicationNameLabel: "player", constants.ApplicationOwnerLabel: "alice",
			}}}
			apps := appfake.NewSimpleClientset()
			r := &ApplicationReconciler{AppClientset: apps, Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(
				am, d, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "player-alice", UID: "ns-uid"}},
			).Build()}
			// The status patch fails because the two fake clients share no storage.
			_ = r.createApplication(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(d)}, d, "player")
			list, err := apps.AppV1alpha1().Applications().List(t.Context(), metav1.ListOptions{})
			require.NoError(t, err)
			if tc.fails {
				require.Empty(t, list.Items)
				return
			}
			require.Len(t, list.Items, 1)
			require.Equal(t, &appv1alpha1.CredentialAccess{ServiceAccount: "player", Owner: "alice", Installation: "ns-uid", Requests: requests}, list.Items[0].Spec.Credentials)
		})
	}
}

func TestDeliverIntegrationTokenRestartsOldPodsOnce(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, appv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))

	deployment := func(name, account string, ready int32) *appsv1.Deployment {
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "player-alice"}}
		d.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}}
		d.Spec.Template.Spec.ServiceAccountName = account
		d.Status.Replicas, d.Status.UpdatedReplicas, d.Status.ReadyReplicas = 1, 1, ready
		return d
	}
	pod := func(app string, token bool) *corev1.Pod {
		p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: app, Namespace: "player-alice", Labels: map[string]string{"app": app}}}
		if token {
			integrationtoken.Inject(p)
		}
		return p
	}
	daemonSet := func(name string, updated int32) *appsv1.DaemonSet {
		d := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "player-alice"}}
		d.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}}
		d.Spec.Template.Spec.ServiceAccountName = "player"
		d.Status.DesiredNumberScheduled, d.Status.UpdatedNumberScheduled, d.Status.NumberReady = 2, updated, 2
		return d
	}
	r := &ApplicationReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		daemonSet("agent", 2), pod("agent", false),
		daemonSet("agent-rolling", 1), pod("agent-rolling", false),
		deployment("old", "player", 1), pod("old", false),
		deployment("current", "player", 1), pod("current", true),
		deployment("rolling", "player", 0), pod("rolling", false),
		deployment("other", "helper", 1), pod("other", false),
	).Build()}
	restarts := func() map[string]string {
		var list appsv1.DeploymentList
		require.NoError(t, r.List(t.Context(), &list))
		got := map[string]string{}
		for _, d := range list.Items {
			if v, ok := d.Spec.Template.Annotations[integrationTokenRestartAnnotation]; ok {
				got[d.Name] = v
			}
		}
		var daemons appsv1.DaemonSetList
		require.NoError(t, r.List(t.Context(), &daemons))
		for _, d := range daemons.Items {
			if v, ok := d.Spec.Template.Annotations[integrationTokenRestartAnnotation]; ok {
				got[d.Name] = v
			}
		}
		return got
	}
	am := &appv1alpha1.ApplicationManager{}
	am.Spec.Config = "v1"
	am.Status.State = appv1alpha1.Upgrading

	pending, err := r.deliverIntegrationToken(t.Context(), "player-alice", "player", am)
	require.NoError(t, err)
	require.True(t, pending)
	require.Empty(t, restarts(), "the upgrade may still replace the pods")

	am.Status.State = appv1alpha1.Running
	pending, err = r.deliverIntegrationToken(t.Context(), "player-alice", "player", am)
	require.NoError(t, err)
	require.True(t, pending, "a rolling workload is checked again")
	first := restarts()
	require.Len(t, first, 2)
	require.Contains(t, first, "old")
	require.Contains(t, first, "agent")

	_, err = r.deliverIntegrationToken(t.Context(), "player-alice", "player", am)
	require.NoError(t, err)
	require.Equal(t, first, restarts())

	am.Spec.Config = "v2"
	_, err = r.deliverIntegrationToken(t.Context(), "player-alice", "player", am)
	require.NoError(t, err)
	require.NotEqual(t, first["old"], restarts()["old"])
}
