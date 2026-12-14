package trafficpolicy

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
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
var appServiceImage = regexp.MustCompile(`(?m)^[ \t]*- name: app-service[ \t]*\r?\n[ \t]+image: (\S+)[ \t]*\r?$`)

// pinnedManifest imports the package's image digest. The CLI defines all RBAC,
// admission and system-rule authority in its embedded release manifest.
func pinnedManifest(dir string) (string, error) {
	config := filepath.Join(dir, "wizard", "config")
	deploy, err := os.ReadFile(filepath.Join(config, "os-framework", "templates", "deploy", "appservice_deploy.yaml"))
	if err != nil {
		return "", err
	}
	pins := appServiceImage.FindAllSubmatch(deploy, -1)
	if len(pins) != 1 || !digestLine.MatchString("          image: "+string(pins[0][1])) {
		return "", fmt.Errorf("expected one pinned app-service image in the release deployment")
	}
	pin := string(pins[0][1])
	result := digestLine.ReplaceAllString(trafficControllerManifest, "          image: "+pin)
	// Older bundles carry a second copy. Reject conflicting image pins or authority.
	data, err := os.ReadFile(filepath.Join(config, "network-policy-controller.yaml"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err == nil && !bytes.Equal(data, []byte(result)) {
		return "", fmt.Errorf("invalid release manifest for %s", controllerName)
	}
	return result, nil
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
	release, err := prepare(ctx, config, installerDir)
	if err != nil {
		return err
	}
	return applyRelease(ctx, dc, strings.NewReader(manifest), release)
}

func applyNetworkController(ctx context.Context, dc dynamic.Interface, manifest io.Reader) error {
	return applyRelease(ctx, dc, manifest, nil)
}

func applyRelease(ctx context.Context, dc dynamic.Interface, manifest io.Reader, release *delivery) error {
	decoder := yaml.NewYAMLOrJSONDecoder(manifest, 4096)
	resources := map[string]schema.GroupVersionResource{
		"CustomResourceDefinition":         {Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"},
		"ConfigMap":                        {Version: "v1", Resource: "configmaps"},
		"ServiceAccount":                   {Version: "v1", Resource: "serviceaccounts"},
		"ClusterRole":                      {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterroles"},
		"ClusterRoleBinding":               {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrolebindings"},
		"ValidatingAdmissionPolicy":        {Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicies"},
		"ValidatingAdmissionPolicyBinding": {Group: "admissionregistration.k8s.io", Version: "v1", Resource: "validatingadmissionpolicybindings"},
		"Deployment":                       {Group: "apps", Version: "v1", Resource: "deployments"},
	}
	expected := map[string]bool{
		"ValidatingAdmissionPolicy/olares-mesh-policy-writer":        true,
		"ValidatingAdmissionPolicyBinding/olares-mesh-policy-writer": true,
	}
	expected["ClusterRole/olares-platform-traffic-admin"] = true
	expected["ClusterRoleBinding/olares-platform-traffic-admin"] = true
	expected["CustomResourceDefinition/platformtrafficpolicies.traffic.olares.io"] = true
	expected["ValidatingAdmissionPolicy/olares-platform-traffic-policy"] = true
	expected["ValidatingAdmissionPolicyBinding/olares-platform-traffic-policy"] = true
	for kind := range resources {
		if kind == "CustomResourceDefinition" {
			continue
		}
		expected[kind+"/"+controllerName] = true
	}
	if release != nil {
		extraResources(resources)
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
		key := obj.GetKind() + "/" + obj.GetName()
		if !ok || !expected[key] || obj.GroupVersionKind().GroupVersion() != gvr.GroupVersion() {
			return fmt.Errorf("unexpected controller manifest resource %s %q", obj.GroupVersionKind(), obj.GetName())
		}
		objects := []*unstructured.Unstructured{obj}
		if release != nil {
			objects = release.transform(obj)
		}
		for _, obj := range objects {
			gvr := resources[obj.GetKind()]
			var client dynamic.ResourceInterface = dc.Resource(gvr)
			switch obj.GetKind() {
			case "Deployment", "ServiceAccount", "ConfigMap", "Role", "RoleBinding":
				if obj.GetNamespace() != "kube-system" {
					return fmt.Errorf("invalid controller namespace")
				}
				client = dc.Resource(gvr).Namespace(obj.GetNamespace())
			}
			obj.SetLabels(map[string]string{catalog.OwnerLabel: controllerName})
			current, err := client.Get(ctx, obj.GetName(), meta.GetOptions{})
			if apierrors.IsNotFound(err) {
				if obj.GetKind() == "ConfigMap" {
					if release != nil {
						if err = release.stage(ctx, obj, nil); err != nil {
							return err
						}
					} else {
						obj.SetAnnotations(map[string]string{"traffic.olares.io/platform-bootstrap": "pending"})
					}
				}
				_, err = client.Create(ctx, obj, meta.CreateOptions{FieldManager: controllerName})
			} else if err == nil {
				if current.GetLabels()[catalog.OwnerLabel] != controllerName || current.GetDeletionTimestamp() != nil || len(current.GetOwnerReferences()) != 0 || current.GetAnnotations()["meta.helm.sh/release-name"] != "" {
					return fmt.Errorf("unexpected owner of %s/%s", obj.GetKind(), obj.GetName())
				}
				// Create establishes ownership atomically. The first subsequent apply
				// transfers defaulted fields (notably VAP matchConstraints) from
				// the create manager to SSA. Bind the patch to the inspected object.
				if obj.GetKind() == "ConfigMap" {
					if release != nil {
						if err = release.stage(ctx, obj, current); err != nil {
							return err
						}
						continue
					}
					if marker := current.GetAnnotations()["traffic.olares.io/platform-bootstrap"]; marker != "" {
						obj.SetAnnotations(map[string]string{"traffic.olares.io/platform-bootstrap": marker})
					}
				}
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
		}
		delete(expected, key)
	}
	if len(expected) != 0 {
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
	if err = observation.Wait(ctx, kube, "baseline", ""); err != nil {
		return err
	}
	return clearDelivery(ctx, config, kube)
}
