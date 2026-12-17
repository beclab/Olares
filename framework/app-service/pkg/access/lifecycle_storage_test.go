//go:build accessenvtest

package access

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/adapters/k8sstore"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestCredentialUpgradeStorage(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true, CRDDirectoryPaths: []string{"../../.olares/config/cluster/crds/app.bytetrade.io_applicationmanagers.yaml"}}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	scheme := runtime.NewScheme()
	require.NoError(t, app.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	ctx := t.Context()
	legacy := &app.ApplicationManager{ObjectMeta: metav1.ObjectMeta{Name: "legacy", Annotations: map[string]string{"bytetrade.io/token": "fixture", "keep": "ok"}}}
	legacy.Spec.AppName = "legacy"
	require.NoError(t, c.Create(ctx, legacy))
	data, err := os.ReadFile("../../.olares/config/cluster/deploy/lifecycle-credentials.yaml")
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}, Templates: []*chart.File{{Name: "templates/credentials.yaml", Data: data}}}
	files, err := engine.Render(ch, map[string]any{"Values": map[string]any{"traffic": true}})
	require.NoError(t, err)
	d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(strings.TrimSpace(files["release/templates/credentials.yaml"])), 4096)
	retirement, err := os.ReadFile("../../../../cli/pkg/upgrade/retire_proxy.go")
	require.NoError(t, err)
	for range 2 {
		o := new(unstructured.Unstructured)
		require.NoError(t, d.Decode(o))
		require.NoError(t, c.Create(ctx, o, client.FieldValidation(metav1.FieldValidationStrict)))
		raw, err := json.Marshal(o.Object["spec"])
		require.NoError(t, err)
		require.Contains(t, string(retirement), fmt.Sprintf("%x", sha256.Sum256(raw)), "retirement must pin the stored %s spec", o.GetKind())
	}
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		err := c.Update(ctx, legacy.DeepCopy(), client.DryRunAll)
		assert.True(check, apierrors.IsForbidden(err), "unexpected admission status %s", apierrors.ReasonForError(err))
		assert.ErrorContains(check, err, "cannot store bearer credentials")
	}, 10*time.Second, 100*time.Millisecond)
	require.NoError(t, k8sstore.RemoveLegacyCredentials(ctx, c))
	got := new(app.ApplicationManager)
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(legacy), got))
	require.Equal(t, map[string]string{"keep": "ok"}, got.Annotations)
	require.NoError(t, c.Update(ctx, got))
}
