package utils

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"reflect"
	"strings"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/storage/driver"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
)

type meshResourceKey struct {
	group, kind, namespace, name string
}

type meshOwnershipRenderer struct {
	release, namespace string
	namespaceFor       func(schema.GroupVersionKind) (bool, error)
	lookup             func(schema.GroupVersionKind, meshResourceKey) (*unstructured.Unstructured, error)
	previous           map[meshResourceKey]schema.GroupVersionKind
}

// The renderer is deliberately scoped to platform and tenant mesh releases.
// Other Helm callers retain the default ownership checks.
func newMeshOwnershipRenderer(ctx context.Context, cfg *action.Configuration, name, namespace string) (postrender.PostRenderer, error) {
	if !meshRelease(name, namespace) {
		return nil, nil
	}
	if cfg.RESTClientGetter == nil {
		return nil, fmt.Errorf("mesh Helm release requires Kubernetes discovery")
	}
	config, err := cfg.RESTClientGetter.ToRESTConfig()
	if err != nil {
		return nil, err
	}
	mapper, err := cfg.RESTClientGetter.ToRESTMapper()
	if err != nil {
		return nil, err
	}
	api, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	r := &meshOwnershipRenderer{release: name, namespace: namespace, previous: map[meshResourceKey]schema.GroupVersionKind{}}
	mappings := make(map[schema.GroupVersionKind]*meta.RESTMapping)
	find := func(gvk schema.GroupVersionKind) (*meta.RESTMapping, error) {
		if mapping := mappings[gvk]; mapping != nil {
			return mapping, nil
		}
		mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		if err == nil {
			mappings[gvk] = mapping
		}
		return mapping, err
	}
	r.namespaceFor = func(gvk schema.GroupVersionKind) (bool, error) {
		mapping, err := find(gvk)
		if err != nil {
			return false, err
		}
		return mapping.Scope.Name() == meta.RESTScopeNameNamespace, nil
	}
	r.lookup = func(gvk schema.GroupVersionKind, key meshResourceKey) (*unstructured.Unstructured, error) {
		mapping, err := find(gvk)
		if err != nil {
			return nil, err
		}
		return api.Resource(mapping.Resource).Namespace(key.namespace).Get(ctx, key.name, metav1.GetOptions{})
	}
	// Dropping an object that Helm tracked in its last deployed manifest can
	// cause Helm to delete it, even after its live ownership changed.
	rel, err := cfg.Releases.Deployed(name)
	if err == driver.ErrNoDeployedReleases || err == driver.ErrReleaseNotFound {
		rel, err = cfg.Releases.Last(name)
	}
	if err != nil && err != driver.ErrNoDeployedReleases && err != driver.ErrReleaseNotFound {
		return nil, fmt.Errorf("read Helm ownership baseline for %s: %w", name, err)
	}
	if rel != nil {
		if _, err := r.render(bytes.NewBufferString(rel.Manifest), true); err != nil {
			return nil, fmt.Errorf("read previous mesh release manifest: %w", err)
		}
	}
	return r, nil
}

func meshRelease(name, namespace string) bool {
	if namespace == "os-framework" {
		return name == "os-framework"
	}
	tenant, ok := strings.CutPrefix(namespace, "user-space-")
	if !ok || tenant == "" {
		return false
	}
	switch name {
	case "auth", "systemserver", "auth-" + tenant, "launcher-" + tenant, "systemserver-" + tenant:
		return true
	}
	return false
}

func (r *meshOwnershipRenderer) Run(in *bytes.Buffer) (*bytes.Buffer, error) {
	return r.render(in, false)
}

func (r *meshOwnershipRenderer) checkRemovedOwnership(rendered map[meshResourceKey]bool) error {
	for key, gvk := range r.previous {
		if rendered[key] {
			continue
		}
		current, err := r.lookup(gvk, key)
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect previous mesh resource %s %s/%s: %w", key.kind, key.namespace, key.name, err)
		}
		if !r.owns(current) {
			return fmt.Errorf("release ownership changed for %s %s/%s", key.kind, key.namespace, key.name)
		}
	}
	return nil
}

func (r *meshOwnershipRenderer) render(in *bytes.Buffer, baseline bool) (*bytes.Buffer, error) {
	reader := yaml.NewYAMLReader(bufio.NewReader(in))
	out := &bytes.Buffer{}
	rendered := map[meshResourceKey]bool{}
	for {
		doc, err := reader.Read()
		if err == io.EOF {
			if !baseline {
				return out, r.checkRemovedOwnership(rendered)
			}
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		var object unstructured.Unstructured
		if err := yaml.Unmarshal(doc, &object); err != nil {
			return nil, fmt.Errorf("decode mesh release resource: %w", err)
		}
		gvk := object.GroupVersionKind()
		key := meshResourceKey{group: gvk.Group, kind: gvk.Kind, namespace: object.GetNamespace(), name: object.GetName()}
		preserve := false
		if r.managedMeshResource(key) {
			namespaced, err := r.namespaceFor(gvk)
			if err == nil {
				if key.namespace == "" && namespaced {
					key.namespace = r.namespace
				}
				if baseline {
					r.previous[key] = gvk
				} else {
					preserve, err = r.preserveExternal(gvk, key, &object)
					rendered[key] = true
				}
			}
			if err != nil && !meta.IsNoMatchError(err) {
				return nil, fmt.Errorf("check mesh resource %s %s/%s: %w", key.kind, key.namespace, key.name, err)
			}
		}
		if !baseline && !preserve {
			out.WriteString("---\n")
			out.Write(doc)
			out.WriteByte('\n')
		}
	}
}

func (r *meshOwnershipRenderer) preserveExternal(gvk schema.GroupVersionKind, key meshResourceKey, desired *unstructured.Unstructured) (bool, error) {
	current, err := r.lookup(gvk, key)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if r.owns(current) {
		return false, nil
	}
	if _, wasOwned := r.previous[key]; wasOwned || current.GetDeletionTimestamp() != nil {
		return false, fmt.Errorf("release ownership changed or the resource is terminating")
	}
	manager := current.GetLabels()["app.kubernetes.io/managed-by"]
	if key.kind == "Namespace" && (manager == "" || manager == "app-gateway") {
		for label, value := range desired.GetLabels() {
			if label != "app.kubernetes.io/managed-by" && current.GetLabels()[label] != value {
				return false, fmt.Errorf("externally managed namespace has a different %s label", label)
			}
		}
		return true, nil
	}
	if manager != "" && manager != "app-gateway" && manager != "app-service" {
		return false, fmt.Errorf("resource is managed by %q", manager)
	}
	for _, field := range []string{"spec", "rules", "roleRef", "subjects", "data"} {
		if !reflect.DeepEqual(current.Object[field], desired.Object[field]) {
			return false, fmt.Errorf("externally managed resource has a different %s contract", field)
		}
	}
	return true, nil
}

func (r *meshOwnershipRenderer) owns(current *unstructured.Unstructured) bool {
	annotations := current.GetAnnotations()
	return current.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" &&
		annotations["meta.helm.sh/release-name"] == r.release && annotations["meta.helm.sh/release-namespace"] == r.namespace
}

func (r *meshOwnershipRenderer) managedMeshResource(key meshResourceKey) bool {
	if key.group == "policy.linkerd.io" || key.group == "gateway.networking.k8s.io" && key.kind == "HTTPRoute" {
		if key.kind != "Server" && key.kind != "HTTPRoute" && key.kind != "MeshTLSAuthentication" && key.kind != "AuthorizationPolicy" {
			return false
		}
		if key.namespace != "" && key.namespace != r.namespace &&
			!(r.namespace == "os-framework" && (key.namespace == "os-gateway" || key.namespace == "os-mesh")) {
			return false
		}
		for _, prefix := range []string{"activation-", "app-env-", "app-gateway-", "app-service-", "bfl-", "control-hub-", "market-", "nonce-", "settings-", "systemserver-", "user-apps-", "users-", "vault-"} {
			if strings.HasPrefix(key.name, prefix) {
				return true
			}
		}
	}
	if r.namespace != "os-framework" {
		return false
	}
	switch key.kind {
	case "Namespace":
		return key.group == "" && (key.name == "os-app-access" || key.name == "os-mesh" || key.name == "os-gateway" || key.name == "os-network")
	case "ConfigMap":
		return key.group == "" && (key.name == "app-access-runtime" || key.name == "l4-app-gateway-mtls")
	case "ServiceAccount":
		return key.group == "" && (key.name == "app-access-controller" || key.name == "bfl-vault")
	case "ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding":
		return key.group == "rbac.authorization.k8s.io" &&
			(strings.HasPrefix(key.name, "olares:app-access:") || strings.HasPrefix(key.name, "olares-entry-mtls-") ||
				strings.HasPrefix(key.name, "olares-l4-system-entry-") || key.name == "linkerd-pki-guardian-entry")
	case "CustomResourceDefinition":
		return key.group == "apiextensions.k8s.io" && strings.HasSuffix(key.name, ".access.olares.io")
	case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
		return key.group == "admissionregistration.k8s.io" &&
			(strings.HasPrefix(key.name, "olares-access-") || strings.HasPrefix(key.name, "olares-entry-mtls-") ||
				key.name == "olares-l4-authz-route-writer" || key.name == "olares-http-mesh-pods" ||
				key.name == "olares-market-backend-mtls-pods" || key.name == "olares-app-service-api-mtls-pods")
	}
	return false
}
