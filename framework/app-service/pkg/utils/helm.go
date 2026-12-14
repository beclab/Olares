package utils

import (
	"bytes"
	"context"
	"io"
	"io/ioutil"
	"strings"

	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	refdocker "github.com/containerd/containerd/reference/docker"
	"github.com/pkg/errors"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	helmLoader "helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/downloader"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/kube"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	v1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/cli-runtime/pkg/resource"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/klog/v2"
)

func actionConfig() (*action.Configuration, error) {
	registryClient, err := registry.NewClient()
	if err != nil {
		return nil, err
	}
	configuration := action.Configuration{
		Releases:       storage.Init(driver.NewMemory()),
		KubeClient:     &kubefake.FailingKubeClient{PrintingKubeClient: kubefake.PrintingKubeClient{Out: ioutil.Discard}},
		Capabilities:   chartutil.DefaultCapabilities,
		RegistryClient: registryClient,
		Log:            func(s string, i ...interface{}) { klog.Infof(s, i...) },
	}
	return &configuration, nil
}

func InitAction() (*action.Install, error) {
	config, err := actionConfig()
	if err != nil {
		klog.Infof("actionConfig err=%v", err)
		return nil, err
	}
	instAction := action.NewInstall(config)
	instAction.Namespace = "spaced"
	instAction.ReleaseName = "test-release"
	instAction.DryRun = true
	return instAction, nil
}

func getChart(instAction *action.Install, filepath string) (*chart.Chart, error) {
	settings := cli.New()
	cp, err := instAction.ChartPathOptions.LocateChart(filepath, settings)
	if err != nil {
		klog.Errorf("locate chart [%s] error: %v", filepath, err)
		return nil, err
	}
	p := getter.All(settings)
	chartRequested, err := helmLoader.Load(cp)
	if err != nil {
		klog.Errorf("Load err=%v", err)
		return nil, err
	}
	if req := chartRequested.Metadata.Dependencies; req != nil {
		if err := action.CheckDependencies(chartRequested, req); err != nil {
			if instAction.DependencyUpdate {
				man := &downloader.Manager{
					ChartPath:  cp,
					Keyring:    instAction.ChartPathOptions.Keyring,
					SkipUpdate: false,
					Getters:    p,
				}
				if err := man.Update(); err != nil {
					return nil, err
				}
				// Reload the chart with the updated Chart.lock file.
				if chartRequested, err = helmLoader.Load(cp); err != nil {
					return nil, err
				}
			} else {

			}
		}
	}
	return chartRequested, nil
}

func GetResourceListFromChart(chartPath string, values map[string]interface{}) (resources kube.ResourceList, err error) {
	return RenderReleaseResources(context.Background(), chartPath, "test-release", "app-namespace", values)
}

// RenderReleaseResources uses the actual release identity for templates which derive
// workload names or placement constraints from .Release.Name or .Release.Namespace.
func RenderReleaseResources(ctx context.Context, chartPath, releaseName, namespace string, values map[string]interface{}) (kube.ResourceList, error) {
	return RenderAdmissionResources(ctx, chartPath, releaseName, namespace, values, false)
}

func RenderAdmissionResources(ctx context.Context, chartPath, releaseName, namespace string, values map[string]interface{}, upgrade bool) (kube.ResourceList, error) {
	instAction, err := InitAction()
	if err != nil {
		return nil, err
	}
	instAction.IsUpgrade = upgrade
	instAction.ReleaseName = releaseName
	instAction.Namespace = namespace
	chartRequested, err := getChart(instAction, chartPath)
	if err != nil {
		klog.Infof("getchart err=%v", err)
		return nil, err
	}

	ret, err := instAction.RunWithContext(ctx, chartRequested, values)
	if err != nil {
		return nil, err
	}

	return ResourceListFromManifest(ret.Manifest)
}

func ResourceListFromManifest(manifest string) (resources kube.ResourceList, err error) {
	var metadataAccessor = meta.NewAccessor()
	d := yaml.NewYAMLOrJSONDecoder(bytes.NewBufferString(manifest), 4096)
	for {
		ext := runtime.RawExtension{}
		if err := d.Decode(&ext); err != nil {
			if err == io.EOF {
				return resources, nil
			}
			return nil, errors.Wrap(err, "error parsing")
		}
		ext.Raw = bytes.TrimSpace(ext.Raw)
		if len(ext.Raw) == 0 || bytes.Equal(ext.Raw, []byte("null")) {
			continue
		}
		obj, _, err := unstructured.UnstructuredJSONScheme.Decode(ext.Raw, nil, nil)
		if err != nil {
			return nil, err
		}
		name, _ := metadataAccessor.Name(obj)
		namespace, _ := metadataAccessor.Namespace(obj)
		info := &resource.Info{
			Namespace: namespace,
			Name:      name,
			Object:    obj,
		}
		resources = append(resources, info)
	}
}

func GetRefFromResourceList(chartPath string, values map[string]interface{}, images []string) (refs []v1alpha1.Ref, err error) {
	resources, err := GetResourceListFromChart(chartPath, values)
	if err != nil {
		klog.Infof("get resourcelist from chart err=%v", err)
		return refs, err
	}
	getPullPolicy := func(imageName string, pullPolicy corev1.PullPolicy) corev1.PullPolicy {
		if pullPolicy != "" {
			return pullPolicy
		}
		if strings.HasSuffix(imageName, ":latest") {
			return corev1.PullAlways
		}
		return corev1.PullIfNotPresent
	}
	seen := make(map[string]struct{})
	for _, r := range resources {
		kind := r.Object.GetObjectKind().GroupVersionKind().Kind
		if kind == "Deployment" {
			var deployment v1.Deployment
			err = scheme.Scheme.Convert(r.Object, &deployment, nil)
			if err != nil {
				return refs, err
			}
			for _, c := range deployment.Spec.Template.Spec.InitContainers {
				refs = append(refs, v1alpha1.Ref{
					Name:            c.Image,
					ImagePullPolicy: getPullPolicy(c.Image, c.ImagePullPolicy),
				})
			}
			for _, c := range deployment.Spec.Template.Spec.Containers {

				refs = append(refs, v1alpha1.Ref{
					Name:            c.Image,
					ImagePullPolicy: getPullPolicy(c.Image, c.ImagePullPolicy),
				})
			}
		}
		if kind == "StatefulSet" {
			var sts v1.StatefulSet
			err = scheme.Scheme.Convert(r.Object, &sts, nil)
			if err != nil {
				return refs, err
			}
			for _, c := range sts.Spec.Template.Spec.InitContainers {
				refs = append(refs, v1alpha1.Ref{
					Name:            c.Image,
					ImagePullPolicy: getPullPolicy(c.Image, c.ImagePullPolicy),
				})
			}
			for _, c := range sts.Spec.Template.Spec.Containers {
				refs = append(refs, v1alpha1.Ref{
					Name:            c.Image,
					ImagePullPolicy: getPullPolicy(c.Image, c.ImagePullPolicy),
				})
			}
		}
	}
	for _, image := range images {
		refs = append(refs, v1alpha1.Ref{
			Name:            image,
			ImagePullPolicy: getPullPolicy(image, ""),
		})
	}
	filteredRefs := make([]v1alpha1.Ref, 0)
	for _, imageRef := range refs {
		if _, ok := seen[imageRef.Name]; !ok {
			named, err := refdocker.ParseDockerRef(imageRef.Name)
			namedRef := imageRef.Name
			if err == nil {
				namedRef = named.String()
			}
			if _, exists := seen[namedRef]; !exists {
				filteredRefs = append(filteredRefs, v1alpha1.Ref{
					Name:            namedRef,
					ImagePullPolicy: imageRef.ImagePullPolicy,
				})
			}

			seen[namedRef] = struct{}{}
		}
	}
	return filteredRefs, nil
}
