package apiserver

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestUninstallDoesNotReplaceNewerOperationCredentials(t *testing.T) {
	f := newUninstallV2Fixture(t, appv1alpha1.Running)
	live := f.currentAM()
	live.Annotations[domain.AnnotationOperationRequestID] = "newer"
	live.Annotations[api.AppTokenKey] = "other-request"
	if err := f.handler.ctrlClient.Update(t.Context(), live); err != nil {
		t.Fatal(err)
	}
	f.handler.deliverUninstallV2(t.Context(), f.req, f.resp, f.am.Name, f.am, f.am.Spec.AppName, defaultUninstallOpts())
	got := f.currentAM()
	if f.rec.Code < 400 || got.Annotations[api.AppTokenKey] != "other-request" || got.Annotations[domain.AnnotationOperationRequestID] != "newer" || got.Spec.OpType != live.Spec.OpType {
		t.Fatal("stale uninstall replaced a newer request")
	}
}

func TestLifecycleTargetIsBoundBeforeMintingCredentials(t *testing.T) {
	am := newUninstallV2Fixture(t, appv1alpha1.Running).am
	if !lifecycleTarget(am, "nginx", "alice", false) || lifecycleTarget(am, "nginx", "bob", false) ||
		lifecycleTarget(am, "other", "alice", false) || !lifecycleTarget(am, "nginx", "admin", true) || lifecycleTarget(am, "other", "admin", true) {
		t.Fatal("lifecycle target was resolved only by name")
	}
	now := metav1.Now()
	am.DeletionTimestamp = &now
	if lifecycleTarget(am, "nginx", "alice", false) || lifecycleTarget(am, "nginx", "admin", true) {
		t.Fatal("deleting target accepted")
	}
}
