package linkerd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-gateway/pkg/linkerdpki"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/kube"
	helmfake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/releaseutil"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	discovery "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/cli-runtime/pkg/resource"
	"k8s.io/client-go/kubernetes/scheme"
	restfake "k8s.io/client-go/rest/fake"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Use Helm's actual release storage, hook sequencing, adoption checks,
// three-way patch generation and prune loop. Only Kubernetes is in memory.
type cluster struct {
	*helmfake.PrintingKubeClient
	c                      client.Client
	framework, mesh        *action.Configuration
	dir                    string
	jobs, deletes, patches int
	stages                 []string
	fail                   string
}

func setup(t *testing.T) *cluster {
	t.Helper()
	dir := t.TempDir()
	must(t, os.CopyFS(filepath.Join(dir, Name), os.DirFS("../../../framework/app-gateway/.olares/config/linkerd")))
	must(t, os.MkdirAll(filepath.Join(dir, framework, "templates"), 0755))
	must(t, os.WriteFile(filepath.Join(dir, framework, "Chart.yaml"), []byte("apiVersion: v2\nname: system\nversion: 0.1.0\n"), 0644))
	c := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			o.SetUID(uuid.NewUUID())
			return c.Create(ctx, o, opts...)
		},
	}).Build()
	k := &cluster{PrintingKubeClient: &helmfake.PrintingKubeClient{Out: io.Discard}, c: c, dir: dir}
	config := func() *action.Configuration {
		return &action.Configuration{Releases: storage.Init(driver.NewMemory()), KubeClient: k, Capabilities: chartutil.DefaultCapabilities, Log: func(string, ...any) {}}
	}
	k.framework, k.mesh = config(), config()
	return k
}

func (k *cluster) Build(r io.Reader, _ bool) (kube.ResourceList, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var list kube.ResourceList
	for _, raw := range releaseutil.SplitManifests(string(data)) {
		o := new(unstructured.Unstructured)
		if err := yaml.Unmarshal([]byte(raw), o); err != nil {
			return nil, err
		}
		gvk := o.GroupVersionKind()
		if gvk.Kind == "" {
			continue
		}
		gvr, _ := meta.UnsafeGuessKindToResource(gvk)
		mapping := &meta.RESTMapping{GroupVersionKind: gvk, Resource: gvr, Scope: meta.RESTScopeRoot}
		if o.GetNamespace() != "" {
			mapping.Scope = meta.RESTScopeNamespace
		}
		httpClient := restfake.CreateHTTPClient(func(req *http.Request) (*http.Response, error) {
			return k.request(req, o)
		})
		cl := &restfake.RESTClient{GroupVersion: gvk.GroupVersion(), NegotiatedSerializer: scheme.Codecs.WithoutConversion(), Client: httpClient}
		list = append(list, &resource.Info{Mapping: mapping, Client: cl, Name: o.GetName(), Namespace: o.GetNamespace(), Object: o})
	}
	return list, nil
}

func (k *cluster) request(req *http.Request, o *unstructured.Unstructured) (*http.Response, error) {
	obj, err := scheme.Scheme.New(o.GroupVersionKind())
	if err != nil {
		return nil, err
	}
	ctx := req.Context()
	live := obj.(client.Object)
	err = k.c.Get(ctx, client.ObjectKeyFromObject(o), live)
	status := 200
	var body any = live
	if apierrors.IsNotFound(err) && req.Method == "POST" {
		created := o.DeepCopy()
		if err := k.create(created); err != nil {
			return nil, err
		}
		body = created
		status = 201
	} else if apierrors.IsNotFound(err) {
		status = 404
		body = &metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: "Failure", Code: 404, Reason: metav1.StatusReasonNotFound}
	} else if err != nil {
		return nil, err
	} else if req.Method == "PATCH" {
		patch, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(o.GetKind(), "WebhookConfiguration") && bytes.Contains(patch, []byte("caBundle")) {
			return nil, fmt.Errorf("attempted webhook trust write")
		}
		if err := k.c.Patch(ctx, live, client.RawPatch(types.PatchType(req.Header.Get("Content-Type")), patch)); err != nil {
			return nil, err
		}
		k.patches++
	} else if req.Method != "GET" {
		if req.Method == "DELETE" {
			k.deletes++
		}
		return nil, fmt.Errorf("unexpected %s for %s", req.Method, key(o))
	}
	obj.GetObjectKind().SetGroupVersionKind(o.GroupVersionKind())
	data, err := json.Marshal(body)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}, err
}

func (k *cluster) Create(list kube.ResourceList) (*kube.Result, error) {
	for _, i := range list {
		if err := k.create(i.Object.(*unstructured.Unstructured).DeepCopy()); err != nil {
			return nil, err
		}
	}
	return &kube.Result{Created: list}, nil
}

func (k *cluster) create(o *unstructured.Unstructured) error {
	ctx := context.Background()
	if o.GetAnnotations()["helm.sh/hook"] != "" {
		if o.GetKind() != "Job" {
			return nil
		}
		k.jobs++
		if k.fail == o.GetName() {
			return fmt.Errorf("failed job")
		}
		switch o.GetName() {
		case "linkerd-pki-init":
			if _, err := linkerdpki.BootstrapIfMissing(ctx, k.c, Namespace); err != nil {
				return err
			}
			_, err := linkerdpki.SyncIdentityToLinkerd(ctx, k.c, Namespace)
			return err
		case "linkerd-webhook-certgen":
			return linkerdpki.EnsureWebhookCerts(ctx, k.c, Namespace, false)
		default:
			return fmt.Errorf("unexpected job %s", o.GetName())
		}
	}
	switch o.GetKind() {
	case "Deployment":
		o.SetGeneration(1)
		o.Object["status"] = map[string]any{"replicas": int64(1), "readyReplicas": int64(1), "availableReplicas": int64(1), "updatedReplicas": int64(1), "observedGeneration": int64(1)}
	case "Service":
		if identify(o).ClusterIP == "" {
			if err := unstructured.SetNestedField(o.Object, "10.0.0.12", "spec", "clusterIP"); err != nil {
				return err
			}
		}
		if err := k.c.Create(ctx, &discovery.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{Name: o.GetName(), Namespace: Namespace, Labels: map[string]string{discovery.LabelServiceName: o.GetName()}},
			Endpoints:  []discovery.Endpoint{{Addresses: []string{"10.0.1.7"}, Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}}},
		}); err != nil {
			return err
		}
	}
	return k.c.Create(ctx, o)
}

func (k *cluster) Update(prev, next kube.ResourceList, force bool) (*kube.Result, error) {
	if len(next) == 1 {
		k.stages = append(k.stages, next[0].Name)
		if k.fail == next[0].Name {
			return &kube.Result{}, fmt.Errorf("interrupted rollout")
		}
	}
	cli := &kube.Client{Log: func(string, ...any) {}}
	return cli.Update(prev, next, force)
}

// A release fixture can be supplied directly from a historical package.
// The default uses the same object identities and the old caBundle placeholder.
func (k *cluster) legacy(t *testing.T) {
	t.Helper()
	var ch *chart.Chart
	var err error
	if dir := os.Getenv("OLARES_TEST_LEGACY_LINKERD"); dir != "" {
		ch, err = loader.Load(dir)
		must(t, err)
	} else {
		ch, err = loader.Load(filepath.Join(k.dir, Name))
		must(t, err)
		ch.Metadata.Name = "system"
		for _, f := range ch.Templates {
			if strings.HasSuffix(f.Name, "validate.yaml") {
				f.Data = nil
			}
			if strings.HasSuffix(f.Name, "linkerd-control-plane.yaml") {
				f.Data = bytes.ReplaceAll(f.Data, []byte(ch.Metadata.AppVersion), []byte("edge-26.5.1"))
			}
			if strings.HasSuffix(f.Name, "linkerd-webhook-certgen.yaml") {
				f.Data = bytes.ReplaceAll(f.Data, []byte("  clientConfig:\n"), []byte("  clientConfig:\n    caBundle: Cg==\n"))
			}
		}
	}
	i := action.NewInstall(k.framework)
	i.ReleaseName, i.Namespace = framework, framework
	r, err := i.RunWithContext(t.Context(), ch, nil)
	must(t, err)
	if len(r.Hooks) != 10 || k.jobs != 2 {
		t.Fatal("missing historical certificate hooks")
	}
}

func (k *cluster) install(ctx context.Context) error {
	return Install(ctx, k.c, k.mesh, k.dir)
}

func (k *cluster) upgrade(ctx context.Context) (*Session, error) {
	return Upgrade(ctx, k.c, k.mesh, k.framework, k.dir)
}

func (k *cluster) detach(ctx context.Context, cfg *action.Configuration) error {
	ch, err := loader.Load(filepath.Join(k.dir, framework))
	if err != nil {
		return err
	}
	u := action.NewUpgrade(cfg)
	u.Namespace = framework
	_, err = u.RunWithContext(ctx, framework, ch, nil)
	return err
}
