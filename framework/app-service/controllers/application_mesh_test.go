package controllers

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// Losing the setting here flips the decision on every workload change, and each
// flip restarts the workload.
func TestUpdateApplicationKeepsMeshOptOut(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, appv1alpha1.AddToScheme(scheme))
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, appsv1.AddToScheme(scheme))
	d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "player", Namespace: "player-alice", Labels: map[string]string{
		constants.ApplicationNameLabel: "player", constants.ApplicationOwnerLabel: "alice",
	}}}
	app := &appv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "player-alice-player"}}
	app.Spec.Name, app.Spec.Namespace, app.Spec.Owner = "player", "player-alice", "alice"
	app.Spec.Settings = map[string]string{meshinagent.SettingOptOutMesh: "disabled", meshinagent.AnnotDecide: "false"}
	r := &ApplicationReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		app, d, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "player-alice"}},
	).Build()}
	require.NoError(t, r.Get(t.Context(), client.ObjectKeyFromObject(app), app))
	require.NoError(t, r.updateApplication(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(d)}, d, app, "player"))
	var got appv1alpha1.Application
	require.NoError(t, r.Get(t.Context(), client.ObjectKeyFromObject(app), &got))
	require.Equal(t, "disabled", got.Spec.Settings[meshinagent.SettingOptOutMesh])
	require.Equal(t, "false", got.Spec.Settings[meshinagent.AnnotDecide])
}
