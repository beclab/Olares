//go:build trafficbundle && accessenvtest

package terminus

import (
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/release/app"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Use the actual packaged wizard and a private API server. Schema validation
// alone is not permission to install before the framework has taken ownership.
func TestPackagedDesktopAccess(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	root, err := filepath.Abs("../../..")
	require.NoError(t, err)
	t.Chdir(root)
	dir := t.TempDir()
	require.NoError(t, app.NewManager(root, dir).Package())
	bundled, err := HasTrafficRelease(dir)
	require.NoError(t, err)
	require.True(t, bundled)

	env := &envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true}
	for _, name := range []string{"appcapabilitysets", "appaccessrequests", "appaccesspolicies"} {
		env.CRDDirectoryPaths = append(env.CRDDirectoryPaths, filepath.Join(dir,
			"wizard/config/settings/templates/crds", name+".access.olares.io.yaml"))
	}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	api, err := url.Parse(cfg.Host)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", api.Hostname())
	home := t.TempDir()
	kube := filepath.Join(home, "config")
	require.NoError(t, os.WriteFile(kube, env.KubeConfig, 0600))
	t.Setenv("HOME", home)
	t.Setenv("KUBECONFIG", kube)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	actual, err := ctrl.GetConfig()
	require.NoError(t, err)
	require.Equal(t, strings.TrimSuffix(cfg.Host, "/"), strings.TrimSuffix(actual.Host, "/"))
	require.Equal(t, cfg.CAData, actual.CAData)
	c, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	ctx := t.Context()
	require.NoError(t, c.Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-app-access"}}))

	files, err := filepath.Glob("framework/app-service/pkg/access/builtin/*.yaml")
	require.NoError(t, err)
	require.Len(t, files, 9)
	counts := map[string]int{}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		require.NoError(t, err)
		dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(string(raw)), 4096)
		for index := 0; ; index++ {
			obj := &unstructured.Unstructured{}
			err := dec.Decode(obj)
			if err == io.EOF {
				require.Positive(t, index)
				break
			}
			require.NoError(t, err)
			counts[obj.GetKind()]++
			if index == 0 && filepath.Base(file) != "market-progress.yaml" {
				require.Equal(t, "AppCapabilitySet", obj.GetKind())
			} else {
				require.Equal(t, "AppAccessPolicy", obj.GetKind())
			}
			key := client.ObjectKeyFromObject(obj)
			require.NoError(t, c.Create(ctx, obj.DeepCopy(), client.DryRunAll, &client.CreateOptions{FieldValidation: metav1.FieldValidationStrict}))
			require.True(t, apierrors.IsNotFound(c.Get(ctx, key, obj)))
			if key.Name == "market-api-v1" {
				port, _, _ := unstructured.NestedString(obj.Object, "spec", "target", "portName")
				require.Equal(t, "appstore-backend", port)
				// A ServicePort name and a named targetPort use different Kubernetes validators.
				for _, tc := range []struct {
					name            string
					service, target bool
				}{
					{strings.Repeat("a", 15), true, true},
					{port, true, false},
					{strings.Repeat("a", 63), true, false},
					{strings.Repeat("a", 64), false, false},
					{"invalid_port", false, false},
				} {
					t.Run("port-"+tc.name, func(t *testing.T) {
						check := func(o client.Object, allowed bool, field string) {
							err := c.Create(ctx, o, client.DryRunAll, &client.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
							if allowed {
								require.NoError(t, err)
								return
							}
							require.True(t, apierrors.IsInvalid(err), "%v", err)
							require.ErrorContains(t, err, field)
						}
						cp := obj.DeepCopy()
						require.NoError(t, unstructured.SetNestedField(cp.Object, tc.name, "spec", "target", "portName"))
						check(cp, tc.service, "spec.target.portName")
						svc := &core.Service{ObjectMeta: metav1.ObjectMeta{Name: "port-contract", Namespace: "os-app-access"},
							Spec: core.ServiceSpec{Ports: []core.ServicePort{{Name: tc.name, Port: 81, TargetPort: intstr.FromInt(8080)}}}}
						check(svc.DeepCopy(), tc.service, "spec.ports[0].name")
						svc.Spec.Ports[0].Name = "http"
						svc.Spec.Ports[0].TargetPort = intstr.FromString(tc.name)
						check(svc, tc.target, "spec.ports[0].targetPort")
					})
				}
			}
			if key.Name == "vault-auth-access" {
				cp := obj.DeepCopy()
				require.NoError(t, unstructured.SetNestedField(cp.Object, "user-space-bob", "spec", "system", "source", "namespace"))
				require.True(t, apierrors.IsInvalid(c.Create(ctx, cp, client.DryRunAll)))
			}
			if key.Name == "vault-rpc-v1" {
				caps, found, err := unstructured.NestedSlice(obj.Object, "spec", "capabilities")
				require.NoError(t, err)
				require.True(t, found)
				require.Len(t, caps, 2)
				for i, method := range []string{"POST", "OPTIONS"} {
					cap := caps[i].(map[string]any)
					require.Equal(t, method, cap["method"])
					require.Equal(t, "RegularExpression", cap["pathType"])
					pattern := cap["path"].(string)
					require.Regexp(t, pattern, "/server")
					require.Regexp(t, pattern, "/server/")
					require.NotRegexp(t, pattern, "/server/admin")
					require.NotRegexp(t, pattern, "/other/server")
					sources := cap["allowedSources"].([]any)
					require.Len(t, sources, 2-i)
					require.Equal(t, "bfl-wizard", sources[0].(map[string]any)["serviceAccount"])
				}
			}
		}

	}
	require.Equal(t, map[string]int{"AppCapabilitySet": 8, "AppAccessPolicy": 19}, counts)
}
