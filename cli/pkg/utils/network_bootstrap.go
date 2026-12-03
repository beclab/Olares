package utils

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	corev1 "k8s.io/api/core/v1"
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

const controllerName = "olares-network-policy"

func InstallNetworkController(ctx context.Context, config *rest.Config, installerDir string) error {
	file, err := os.Open(filepath.Join(installerDir, "wizard", "config", "network-policy-controller.yaml"))
	if err != nil {
		return err
	}
	defer file.Close()
	dc, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	return applyNetworkController(ctx, dc, file)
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

// EnsureNetworkController recovers interrupted installs that resume directly
// at the platform phase, as well as clusters upgrading from the Helm writer.
func EnsureNetworkController(ctx context.Context, config *rest.Config, installerDir string) error {
	if err := InstallNetworkController(ctx, config, installerDir); err != nil {
		return err
	}
	return WaitForNetworkController(ctx, config)
}

func WaitForNetworkController(ctx context.Context, config *rest.Config) error {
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
	var svc *corev1.Service
	var endpoints *corev1.Endpoints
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
			if catalog.LegacyIngressName(p.Name) && len(p.Spec.Ingress) > 0 {
				return ns.Name + "/" + p.Name + " to retire", nil
			}
			policies[p.Name] = p
		}
		if !catalog.IsDeny(policies["olares-namespace-default-deny-ingress"]) {
			return ns.Name + "/olares-namespace-default-deny-ingress", nil
		}
		expectedPolicies := append(catalog.Static(ns.Name), catalog.InternalIngress(&ns)...)
		switch ns.Name {
		case "kube-system", "os-framework", "os-mesh":
			if svc == nil {
				svc, err = kube.CoreV1().Services("default").Get(ctx, "kubernetes", meta.GetOptions{})
				if err != nil {
					if apierrors.IsNotFound(err) {
						return "default/kubernetes Service", nil
					}
					return "", err
				}
				endpoints, err = kube.CoreV1().Endpoints("default").Get(ctx, "kubernetes", meta.GetOptions{})
				if err != nil {
					if apierrors.IsNotFound(err) {
						return "default/kubernetes Endpoints", nil
					}
					return "", err
				}
				if !catalog.KubernetesAPIDestinationsReady(svc, endpoints) {
					return "ready Kubernetes HTTPS endpoints", nil
				}
			}
			expectedPolicies = append(expectedPolicies, catalog.ControlPlaneBootstrapPolicies(ns.Name, svc, endpoints)...)
		}
		for _, expected := range expectedPolicies {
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
