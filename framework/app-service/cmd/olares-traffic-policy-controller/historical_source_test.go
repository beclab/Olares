package main

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/testfixture"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// The upgrade suite edits the old mutable singleton. Keep its input adapter
// entirely outside the controller binary. Fresh enrollment, restarts and
// switches use platform.Open with the actual installer in delivery_test.go.
func installHistoricalSource(t *testing.T, ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface) {
	t.Helper()
	cms := kube.CoreV1().ConfigMaps("kube-system")
	record, err := cms.Get(ctx, catalog.Owner, meta.GetOptions{})
	require.NoError(t, err)
	want := &unstructured.Unstructured{Object: map[string]any{"spec": testfixture.Spec()}}
	want.SetGroupVersionKind(platform.Resource.GroupVersion().WithKind("PlatformTrafficPolicy"))
	want.SetName(platform.Name)
	want.SetAnnotations(map[string]string{platform.Binding: string(record.UID)})
	var created *unstructured.Unstructured
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		created, err = dc.Resource(platform.Resource).Create(ctx, want, meta.CreateOptions{})
		require.NoError(check, err)
	}, 20*time.Second, 200*time.Millisecond)
	require.Equal(t, want.Object["spec"], created.Object["spec"])
	record.Annotations[platform.BootstrapMarker] = string(created.GetUID())
	_, err = cms.Update(ctx, record, meta.UpdateOptions{})
	require.NoError(t, err)
	revision, _, err := platform.Compile(created)
	require.NoError(t, err)
	revision.Activate()
}

type historicalSource struct {
	kube         kubernetes.Interface
	dc           dynamic.Interface
	root, record types.UID
	generation   int64
	digest       string
}

func openHistoricalSource(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface) (policySource, error) {
	cm, err := kube.CoreV1().ConfigMaps("kube-system").Get(ctx, catalog.Owner, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	source := &historicalSource{kube: kube, dc: dc, root: types.UID(cm.Annotations[platform.BootstrapMarker]), record: cm.UID}
	if err = source.sync(ctx); err != nil {
		return nil, err
	}
	return source, nil
}

func (s *historicalSource) sync(ctx context.Context) error {
	api := s.dc.Resource(platform.Resource)
	root, err := api.Get(ctx, platform.Name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if root.GetUID() != s.root || root.GetDeletionTimestamp() != nil || root.GetAnnotations()[platform.Binding] != string(s.record) {
		return fmt.Errorf("unbound legacy fixture")
	}
	revision, digest, failure := platform.Compile(root)
	if failure != nil && s.generation == 0 {
		return failure
	}
	if failure == nil && root.GetGeneration() != s.generation {
		revision.Activate()
		s.generation, s.digest = root.GetGeneration(), digest
	}
	status := platform.CompilationStatus(root, s.generation, s.digest, failure)
	if failure == nil {
		rows, err := platform.HTTPStatus(ctx, s.dc, s.kube)
		if err != nil {
			return err
		}
		status["rules"] = rows
	}
	if !reflect.DeepEqual(root.Object["status"], status) {
		root.Object["status"] = status
		_, err = api.UpdateStatus(ctx, root, meta.UpdateOptions{})
	}
	return err
}
func (s *historicalSource) Run(ctx context.Context) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := s.sync(ctx); err != nil && !apierrors.IsConflict(err) && ctx.Err() == nil {
				return err
			}
		}
	}
}
