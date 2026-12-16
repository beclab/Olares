package ctrladapter

import (
	"context"
	"testing"
	"time"

	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/event"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/fake"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/handlers"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/runner"
)

// TestApplicationToAM pins that an Application enqueues the AM of the
// same name: both are {namespace}-{app}.
func TestApplicationToAM(t *testing.T) {
	app := &appv1.Application{ObjectMeta: metav1.ObjectMeta{Name: "demo-alice-demo"}}
	got := applicationToAM(context.Background(), app)
	if len(got) != 1 || got[0].Name != "demo-alice-demo" || got[0].Namespace != "" {
		t.Fatalf("applicationToAM = %+v, want one request for demo-alice-demo", got)
	}
}

// TestApplicationDeleted pins that only deletions pass the predicate.
func TestApplicationDeleted(t *testing.T) {
	app := &appv1.Application{ObjectMeta: metav1.ObjectMeta{Name: "a"}}
	if applicationDeleted.Create(event.CreateEvent{Object: app}) {
		t.Error("create passed")
	}
	if applicationDeleted.Update(event.UpdateEvent{ObjectOld: app, ObjectNew: app}) {
		t.Error("update passed")
	}
	if applicationDeleted.Generic(event.GenericEvent{Object: app}) {
		t.Error("generic passed")
	}
	if !applicationDeleted.Delete(event.DeleteEvent{Object: app}) {
		t.Error("delete did not pass")
	}
}

// TestApplicationDeleted_RunningSelfHeals runs the watch end to end in the
// adapter: a Running AM whose Application is gone (helm uninstall out
// of band) moves to Uninstalling when the deletion enqueues it.
func TestApplicationDeleted_RunningSelfHeals(t *testing.T) {
	table := domain.NewDefaultTable()
	handlers.Register(table)
	amStore := fake.NewAMStore()
	r, err := runner.New(runner.Config{
		Engine:      domain.NewEngine(table),
		AMStore:     amStore,
		WorkloadOps: &fake.WorkloadOps{},
		Validator:   &fake.InstallValidator{},
		ImagePuller: fake.NewImagePuller(),
		Recorder:    &fake.EventRecorder{},
		Clock:       fake.NewClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)),
	})
	if err != nil {
		t.Fatalf("runner.New: %v", err)
	}
	t.Cleanup(r.Stop)

	const name = "demo-alice-demo"
	amStore.Add(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: appv1.ApplicationManagerSpec{
			AppName: "demo", AppOwner: "alice",
			AppNamespace: "demo-alice",
			Type:         appv1.App,
		},
		Status: appv1.ApplicationManagerStatus{State: appv1.Running},
	})
	// No Application: it was deleted out of band.
	app := &appv1.Application{ObjectMeta: metav1.ObjectMeta{Name: name}}

	rec := &Reconciler{Runner: r}
	for _, req := range applicationToAM(context.Background(), app) {
		if _, err := rec.Reconcile(context.Background(), req); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
	}

	am, err := amStore.Get(context.Background(), name)
	if err != nil {
		t.Fatalf("Get AM: %v", err)
	}
	if am.Status.State != appv1.Uninstalling {
		t.Fatalf("AM state = %s, want %s", am.Status.State, appv1.Uninstalling)
	}
}
