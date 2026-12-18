package helmops_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/helmops"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestStopAllWaitsForTerminatingSharedServer(t *testing.T) {
	am := &appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "player-alice", Annotations: map[string]string{api.AppStopAllKey: "false"}},
		Spec: appv1.ApplicationManagerSpec{
			AppName: "player", AppOwner: "alice", AppNamespace: "player-alice",
			Config: `{"APIVersion":"v2","SubCharts":[{"Name":"encoder","Shared":true}]}`,
		},
	}
	now := metav1.Now()
	server := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "encoder-0", Namespace: "encoder-shared",
			DeletionTimestamp: &now, Finalizers: []string{"test/wait"},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	c := testutil.NewFakeClient(server)
	if err := helmops.WaitForPodsGone(t.Context(), am, c); err != nil {
		t.Fatalf("client-only stop waited for shared server: %v", err)
	}
	am.Annotations[api.AppStopAllKey] = "true"
	c = testutil.NewFakeClient(am, server)
	if err := helmops.SuspendV2AppAll(t.Context(), c, am); err != nil {
		t.Fatal(err)
	}
	// A replacement controller resumes the stop with only the persisted AM.
	var recovered appv1.ApplicationManager
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(am), &recovered); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := helmops.WaitForPodsGone(ctx, &recovered, c); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stop-all returned while the shared server was terminating: %v", err)
	}
	server.Status.Phase = corev1.PodSucceeded
	c = testutil.NewFakeClient(server)
	if err := helmops.WaitForPodsGone(t.Context(), am, c); err != nil {
		t.Fatalf("stop-all with terminated shared server: %v", err)
	}
}
