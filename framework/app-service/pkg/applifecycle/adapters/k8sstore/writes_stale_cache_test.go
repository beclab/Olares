package k8sstore_test

import (
	"context"
	"errors"
	"testing"

	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/k8sstore"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/ports"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
)

// laggingCache serves the ApplicationManager as it was when frozen,
// like an informer that has not received the watch events for the
// writes since. Writes go through to the underlying client.
type laggingCache struct {
	client.Client
	frozen *appv1.ApplicationManager
}

func (l *laggingCache) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if am, ok := obj.(*appv1.ApplicationManager); ok && key.Name == l.frozen.Name {
		l.frozen.DeepCopyInto(am)
		return nil
	}
	return l.Client.Get(ctx, key, obj, opts...)
}

func newLaggingStore(t *testing.T, seed *appv1.ApplicationManager) (*k8sstore.Store, client.Client, *appv1.ApplicationManager) {
	t.Helper()
	c := testutil.NewFakeClient(seed)
	stored := mustGet(t, c, seed.Name)
	cache := &laggingCache{Client: c, frozen: stored.DeepCopy()}
	return k8sstore.New(cache, k8sstore.WithLiveReader(c)), c, stored
}

// Leaving Stopping deletes the stop-all annotations and then writes
// the state, both in one Reconcile. The cache has not seen the first
// write when the second one runs.
func TestWrites_StatusAfterOwnSpecWriteSucceedsOnStaleCache(t *testing.T) {
	ctx := context.Background()
	s, c, stored := newLaggingStore(t, &appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "am",
			Annotations: map[string]string{"bytetrade.io/stop-all": "false", "keep": "yes"},
		},
		Status: appv1.ApplicationManagerStatus{
			State:   appv1.Stopping,
			Payload: map[string]string{"stopping.phase": "scale"},
		},
	})

	specRV, err := s.PatchSpecAndAnnotations(ctx, "am", stored.ResourceVersion, nil,
		&ports.AnnotationPatch{Delete: []string{"bytetrade.io/stop-all"}})
	if err != nil {
		t.Fatalf("PatchSpecAndAnnotations: %v", err)
	}
	statusRV, err := s.PatchStatus(ctx, "am", specRV, ports.StatusPatch{
		State:   appv1.Stopped,
		Payload: map[string]string{},
	})
	if err != nil {
		t.Fatalf("PatchStatus on the version the spec write produced: %v", err)
	}

	after := mustGet(t, c, "am")
	if statusRV != after.ResourceVersion || statusRV == specRV {
		t.Fatalf("PatchStatus returned %q; stored %q, spec write produced %q", statusRV, after.ResourceVersion, specRV)
	}
	if after.Status.State != appv1.Stopped || len(after.Status.Payload) != 0 {
		t.Fatalf("status = %q payload=%v, want Stopped with an empty payload", after.Status.State, after.Status.Payload)
	}
	if _, ok := after.Annotations["bytetrade.io/stop-all"]; ok {
		t.Fatal("status write restored the annotation the spec write deleted")
	}
	if after.Annotations["keep"] != "yes" {
		t.Fatalf("annotations = %v, want keep=yes", after.Annotations)
	}
}

func TestWrites_SpecAfterOwnStatusWriteSucceedsOnStaleCache(t *testing.T) {
	ctx := context.Background()
	s, c, stored := newLaggingStore(t, &appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "am"},
		Spec:       appv1.ApplicationManagerSpec{OpType: appv1.InstallOp},
		Status:     appv1.ApplicationManagerStatus{State: appv1.Installing, Message: "installing"},
	})

	statusRV, err := s.PatchStatus(ctx, "am", stored.ResourceVersion, ports.StatusPatch{
		Message: "phase two",
	})
	if err != nil {
		t.Fatalf("PatchStatus: %v", err)
	}
	if _, err := s.PatchSpecAndAnnotations(ctx, "am", statusRV,
		&ports.SpecPatch{Config: "rendered"}, nil); err != nil {
		t.Fatalf("PatchSpecAndAnnotations on the version the status write produced: %v", err)
	}

	after := mustGet(t, c, "am")
	if after.Spec.Config != "rendered" {
		t.Fatalf("spec.config = %q, want rendered", after.Spec.Config)
	}
	if after.Status.Message != "phase two" {
		t.Fatalf("status.message = %q; the spec write reverted the status write", after.Status.Message)
	}
}

// The Runner treats NotFound as a deleted AM, a benign skip. A cache
// still holding the deleted object must not turn that into Conflict.
func TestWrites_StaleCacheReportsDeletionAsNotFound(t *testing.T) {
	ctx := context.Background()
	s, c, stored := newLaggingStore(t, &appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "am"},
		Status:     appv1.ApplicationManagerStatus{State: appv1.Stopping},
	})

	specRV, err := s.PatchSpecAndAnnotations(ctx, "am", stored.ResourceVersion, nil,
		&ports.AnnotationPatch{Set: map[string]string{"mine": "1"}})
	if err != nil {
		t.Fatalf("PatchSpecAndAnnotations: %v", err)
	}
	if err := c.Delete(ctx, mustGet(t, c, "am")); err != nil {
		t.Fatalf("delete: %v", err)
	}

	_, err = s.PatchStatus(ctx, "am", specRV, ports.StatusPatch{State: appv1.Stopped})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("PatchStatus on a deleted AM = %v, want NotFound", err)
	}
	var notSent *ports.WriteNotSent
	if errors.As(err, &notSent) {
		t.Fatal("deleted AM reported as a patch that was not sent")
	}
}

// Another writer changed the object after our write. The live read
// sees its version, not ours, and the write must still conflict.
func TestWrites_StaleCacheStillConflictsWithForeignWrite(t *testing.T) {
	ctx := context.Background()
	s, c, stored := newLaggingStore(t, &appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "am"},
		Status:     appv1.ApplicationManagerStatus{State: appv1.Stopping},
	})

	specRV, err := s.PatchSpecAndAnnotations(ctx, "am", stored.ResourceVersion, nil,
		&ports.AnnotationPatch{Set: map[string]string{"mine": "1"}})
	if err != nil {
		t.Fatalf("PatchSpecAndAnnotations: %v", err)
	}
	foreign := mustGet(t, c, "am")
	foreign.Spec.OpType = appv1.ResumeOp
	if err := c.Update(ctx, foreign); err != nil {
		t.Fatalf("foreign update: %v", err)
	}
	before := mustGet(t, c, "am")

	_, err = s.PatchStatus(ctx, "am", specRV, ports.StatusPatch{State: appv1.Stopped})
	if !apierrors.IsConflict(err) {
		t.Fatalf("PatchStatus after a foreign write = %v, want Conflict", err)
	}
	if _, err := s.PatchSpecAndAnnotations(ctx, "am", specRV, &ports.SpecPatch{OpType: appv1.StopOp}, nil); !apierrors.IsConflict(err) {
		t.Fatalf("PatchSpecAndAnnotations after a foreign write = %v, want Conflict", err)
	}
	if after := mustGet(t, c, "am"); after.ResourceVersion != before.ResourceVersion {
		t.Fatalf("conflicting writes changed the object: resourceVersion %q -> %q", before.ResourceVersion, after.ResourceVersion)
	}
}

// errReader fails every read. A patch that has not been sent must
// surface that failure as WriteNotSent and leave the object alone.
type errReader struct{ err error }

func (r errReader) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return r.err
}

func (r errReader) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return r.err
}

type errGetClient struct {
	client.Client
	err error
}

func (c errGetClient) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return c.err
}

func TestWrites_LiveReadErrorIsNotSent(t *testing.T) {
	ctx := context.Background()
	c := testutil.NewFakeClient(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "am"},
		Status:     appv1.ApplicationManagerStatus{State: appv1.Stopping},
	})
	stored := mustGet(t, c, "am")
	cache := &laggingCache{Client: c, frozen: stored.DeepCopy()}
	s := k8sstore.New(cache, k8sstore.WithLiveReader(errReader{err: errors.New("apiserver timeout")}))

	specRV, err := s.PatchSpecAndAnnotations(ctx, "am", stored.ResourceVersion, nil,
		&ports.AnnotationPatch{Set: map[string]string{"mine": "1"}})
	if err != nil {
		t.Fatalf("PatchSpecAndAnnotations: %v", err)
	}
	before := mustGet(t, c, "am")

	_, err = s.PatchStatus(ctx, "am", specRV, ports.StatusPatch{State: appv1.Stopped})
	var notSent *ports.WriteNotSent
	if !errors.As(err, &notSent) {
		t.Fatalf("PatchStatus = %v, want WriteNotSent", err)
	}
	after := mustGet(t, c, "am")
	if after.ResourceVersion != before.ResourceVersion || after.Status.State != appv1.Stopping {
		t.Fatalf("status write changed the object to rv=%s state=%s", after.ResourceVersion, after.Status.State)
	}
}

func TestGetLive_ReadsThroughLaggingCache(t *testing.T) {
	ctx := context.Background()
	s, c, stored := newLaggingStore(t, &appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "am"},
		Spec:       appv1.ApplicationManagerSpec{Config: "old"},
		Status:     appv1.ApplicationManagerStatus{State: appv1.Installing},
	})
	if _, err := s.PatchStatus(ctx, "am", stored.ResourceVersion, ports.StatusPatch{
		Reason: "ExposePortsStarted",
	}); err != nil {
		t.Fatalf("PatchStatus: %v", err)
	}

	cached, err := s.Get(ctx, "am")
	if err != nil {
		t.Fatal(err)
	}
	if cached.ResourceVersion != stored.ResourceVersion {
		t.Fatalf("cache ResourceVersion = %q, want the frozen %q", cached.ResourceVersion, stored.ResourceVersion)
	}
	live, err := s.GetLive(ctx, "am")
	if err != nil {
		t.Fatalf("GetLive: %v", err)
	}
	server := mustGet(t, c, "am")
	if live.ResourceVersion != server.ResourceVersion || live.ResourceVersion == cached.ResourceVersion {
		t.Fatalf("GetLive ResourceVersion = %q, cache %q, server %q", live.ResourceVersion, cached.ResourceVersion, server.ResourceVersion)
	}
	if live.Status.Reason != "ExposePortsStarted" {
		t.Fatalf("GetLive status.reason = %q, want ExposePortsStarted", live.Status.Reason)
	}
}

func TestWrites_CacheReadErrorIsNotSent(t *testing.T) {
	ctx := context.Background()
	c := testutil.NewFakeClient(&appv1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "am"},
		Status:     appv1.ApplicationManagerStatus{State: appv1.Stopping},
	})
	before := mustGet(t, c, "am")
	s := k8sstore.New(errGetClient{Client: c, err: errors.New("cache timeout")})

	_, err := s.PatchStatus(ctx, "am", before.ResourceVersion, ports.StatusPatch{State: appv1.Stopped})
	var notSent *ports.WriteNotSent
	if !errors.As(err, &notSent) {
		t.Fatalf("PatchStatus = %v, want WriteNotSent", err)
	}
	after := mustGet(t, c, "am")
	if after.ResourceVersion != before.ResourceVersion || after.Status.State != appv1.Stopping {
		t.Fatalf("status write changed the object to rv=%s state=%s", after.ResourceVersion, after.Status.State)
	}
}
