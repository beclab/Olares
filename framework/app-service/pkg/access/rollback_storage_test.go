//go:build accessenvtest

package access

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	extensions "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestAccessStorageRollback(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false)}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	cs, err := extensions.NewForConfig(cfg)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	c := cs.ApiextensionsV1().CustomResourceDefinitions()

	objects, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	guard, err := os.ReadFile("../../.olares/config/cluster/deploy/access-storage-guard.yaml")
	require.NoError(t, err)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "release"}, Templates: []*chart.File{{Name: "templates/storage.yaml", Data: guard}}}

	render := func() (map[string]string, error) {
		return engine.RenderWithClient(ch, map[string]any{"Values": map[string]any{}}, cfg)
	}
	_, err = render()
	require.ErrorContains(t, err, "upgrade settings")
	defs := definitions(t)
	for i := range defs {
		_, err = c.Create(ctx, &defs[i], metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
		require.NoError(t, err)
	}
	var files map[string]string
	require.Eventually(t, func() bool {
		files, err = render()
		return err == nil
	}, 10*time.Second, 100*time.Millisecond)

	d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(strings.TrimSpace(files["release/templates/storage.yaml"])), 4096)
	for range 2 {
		obj := new(unstructured.Unstructured)
		require.NoError(t, d.Decode(obj))
		require.NoError(t, objects.Create(ctx, obj, client.FieldValidation(metav1.FieldValidationStrict)))
	}
	dry := metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}}
	for _, def := range defs {
		current, err := c.Get(ctx, def.Name, metav1.GetOptions{})
		require.NoError(t, err)
		// A rollback can keep the retention annotation while narrowing only the schema.
		old := current.DeepCopy()
		schema := old.Spec.Versions[0].Schema.OpenAPIV3Schema
		// A valid but incompatible schema change must fail at admission.
		spec := schema.Properties["spec"]
		spec.MaxProperties = ptr.To(int64(1))
		schema.Properties["spec"] = spec

		require.Eventually(t, func() bool {
			_, err := c.Update(ctx, old, dry)
			return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "reviewed migration")
		}, 10*time.Second, 100*time.Millisecond)
		err = c.Delete(ctx, def.Name, metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}})
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		delete(current.Annotations, "helm.sh/resource-policy")
		_, err = c.Update(ctx, current, dry)
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		current.Annotations["helm.sh/resource-policy"] = "keep"
		current.Annotations["example.org/revision"] = "rollback"
		_, err = c.Update(ctx, current, dry)
		require.NoError(t, err)
	}
}
