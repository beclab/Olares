package trafficpolicy

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	equality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
)

const controllerName = catalog.Owner

//go:embed olares-traffic-policy-controller.yaml
var trafficControllerManifest string

var digestLine = regexp.MustCompile(`(?m)^          image: beclab/app-service@sha256:[0-9a-f]{64}$`)
var sourceImageLine = regexp.MustCompile(`(?m)^          image: beclab/app-service:[a-zA-Z0-9._-]+$`)

// pinnedManifest imports the package's image digest. The CLI defines all RBAC,
// admission and system-rule authority in its embedded release manifest.
func pinnedManifest(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "wizard", "config", "network-policy-controller.yaml"))
	if err != nil {
		return "", err
	}
	image := digestLine.Find(data)
	if image == nil || string(data) != sourceImageLine.ReplaceAllString(trafficControllerManifest, string(image)) {
		return "", fmt.Errorf("invalid release manifest for %s", controllerName)
	}
	return string(data), nil
}

// Install applies the release-pinned controller after the Kubernetes API is available.
func Install(ctx context.Context, config *rest.Config, installerDir string) error {
	manifest, err := pinnedManifest(installerDir)
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	// This rollout targets fresh installs. Two fail-closed admission bindings
	// with different writer identities would prevent either controller writing.
	bindings := dc.Resource(schema.GroupVersionResource{Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicybindings"})
	if _, err := bindings.Get(ctx, "olares-network-policy", meta.GetOptions{}); err == nil {
		return fmt.Errorf("existing network-policy writer requires a separate identity migration")
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	return applyNetworkController(ctx, dc, strings.NewReader(manifest))
}

func applyNetworkController(ctx context.Context, dc dynamic.Interface, manifest io.Reader) error {
	decoder := yaml.NewYAMLOrJSONDecoder(manifest, 4096)
	resources := map[string]schema.GroupVersionResource{
		"ServiceAccount":                   {Version: "v1", Resource: "serviceaccounts"},
		"ClusterRole":                      {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterroles"},
		"ClusterRoleBinding":               {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrolebindings"},
		"ValidatingAdmissionPolicy":        {Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicies"},
		"ValidatingAdmissionPolicyBinding": {Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicybindings"},
		"Deployment":                       {Group: "apps", Version: "v1", Resource: "deployments"},
	}
	for {
		obj := &unstructured.Unstructured{}
		err := decoder.Decode(obj)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		gvr, ok := resources[obj.GetKind()]
		if !ok || obj.GetName() != controllerName || obj.GroupVersionKind().GroupVersion() != gvr.GroupVersion() {
			return fmt.Errorf("unexpected controller manifest resource %s", obj.GroupVersionKind())
		}
		var client dynamic.ResourceInterface = dc.Resource(gvr)
		if obj.GetKind() == "Deployment" || obj.GetKind() == "ServiceAccount" {
			if obj.GetNamespace() != "kube-system" {
				return fmt.Errorf("invalid controller namespace")
			}
			client = dc.Resource(gvr).Namespace(obj.GetNamespace())
		}
		if obj.GetKind() == "Deployment" {
			if err := unstructured.SetNestedField(obj.Object, systemrules.Release, "spec", "template", "metadata", "annotations", "access.olares.io/system-rule-catalog"); err != nil {
				return err
			}
		}
		obj.SetLabels(map[string]string{catalog.OwnerLabel: controllerName})
		current, err := client.Get(ctx, obj.GetName(), meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = client.Create(ctx, obj, meta.CreateOptions{FieldManager: controllerName})
		} else if err == nil {
			if current.GetLabels()[catalog.OwnerLabel] != controllerName || current.GetDeletionTimestamp() != nil || len(current.GetOwnerReferences()) != 0 || current.GetAnnotations()["meta.helm.sh/release-name"] != "" {
				return fmt.Errorf("unexpected owner of %s/%s", obj.GetKind(), obj.GetName())
			}
			// Create establishes ownership atomically. The first subsequent apply
			// transfers defaulted fields (notably VAP matchConstraints) from
			// the create manager to SSA. Bind the patch to the inspected object.
			obj.SetUID(current.GetUID())
			obj.SetResourceVersion(current.GetResourceVersion())
			data, marshalErr := obj.MarshalJSON()
			if marshalErr != nil {
				return marshalErr
			}
			_, err = client.Patch(ctx, obj.GetName(), types.ApplyPatchType, data, meta.PatchOptions{FieldManager: controllerName, Force: ptr.To(true)})
		}
		if err != nil {
			return fmt.Errorf("install %s/%s: %w", obj.GetKind(), obj.GetName(), err)
		}
		delete(resources, obj.GetKind())
	}
	if len(resources) != 0 {
		return fmt.Errorf("incomplete network controller manifest")
	}
	return nil
}

// Ensure installs the controller and waits for its policies on platform setup or upgrade.
func Ensure(ctx context.Context, config *rest.Config, installerDir string) error {
	if err := Install(ctx, config, installerDir); err != nil {
		return err
	}
	return WaitForReady(ctx, config)
}

// WaitForReady waits for the current controller replica and its namespace ingress policies.
func WaitForReady(ctx context.Context, config *rest.Config) error {
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	var pending string
	err = wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		var err error
		pending, err = pendingNetworkController(ctx, kube)
		return pending == "" && err == nil, err
	})
	if err != nil && pending != "" {
		return fmt.Errorf("waiting for network policy %s: %w", pending, err)
	}
	return err
}

func pendingNetworkController(ctx context.Context, kube kubernetes.Interface) (string, error) {
	deploy, err := kube.AppsV1().Deployments("kube-system").Get(ctx, controllerName, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "controller Deployment", nil
	}
	if err != nil {
		return "", err
	}
	if deploy.DeletionTimestamp != nil || deploy.Generation != deploy.Status.ObservedGeneration || deploy.Status.UpdatedReplicas != 1 || deploy.Status.ReadyReplicas != 1 {
		return "current controller replica", nil
	}
	namespaces, err := kube.CoreV1().Namespaces().List(ctx, meta.ListOptions{})
	if err != nil {
		return "", err
	}
	for _, ns := range namespaces.Items {
		if ns.DeletionTimestamp != nil {
			continue
		}
		list, err := kube.NetworkingV1().NetworkPolicies(ns.Name).List(ctx, meta.ListOptions{})
		if err != nil {
			return "", err
		}
		policies := make(map[string]*netv1.NetworkPolicy, len(list.Items))
		for i := range list.Items {
			p := &list.Items[i]
			if catalog.RetiredGPUIngress(p) {
				return ns.Name + "/" + p.Name + " to retire", nil
			}
			switch p.Labels[catalog.OwnerLabel] {
			case catalog.Owner, "app-service", "access-policy":
				if slices.Contains(p.Spec.PolicyTypes, netv1.PolicyTypeEgress) || len(p.Spec.Egress) > 0 || p.Labels["gateway.olares.io/transport-route"] != "" {
					return ns.Name + "/" + p.Name + " to retire before ingress-only installation", nil
				}
			}
			if catalog.SupersededMiddlewareIngress(p) != "" || (catalog.LegacyIngressName(p.Name) && len(p.Spec.Ingress) > 0) {
				return ns.Name + "/" + p.Name + " to retire", nil
			}
			policies[p.Name] = p
		}
		if ns.Name != catalog.GPUNamespace && !catalog.IsDeny(policies[catalog.NamespaceDenyIngress]) {
			return ns.Name + "/" + catalog.NamespaceDenyIngress, nil
		}
		expectedPolicies := append(catalog.Static(ns.Name), catalog.InternalIngress(&ns)...)
		middleware, err := catalog.MiddlewareIngress(ns.Name, func(name string) (*core.Service, error) {
			return kube.CoreV1().Services(ns.Name).Get(ctx, name, meta.GetOptions{})
		})
		if err != nil {
			return "", err
		}
		for _, expected := range append(expectedPolicies, middleware...) {
			if deploy.Spec.Template.Annotations[catalog.TenantProxyAnnotation] == "retired" {
				catalog.WithdrawTenantProxy(&expected)
			}
			p := policies[catalog.Prefix+expected.Name]
			if p == nil {
				return ns.Name + "/" + catalog.Prefix + expected.Name, nil
			}
			if p.DeletionTimestamp != nil || p.Labels[catalog.OwnerLabel] != catalog.Owner || !equality.Semantic.DeepEqual(expected.Spec, p.Spec) {
				return ns.Name + "/" + p.Name + " to converge", nil
			}
		}
	}
	return "", nil
}
