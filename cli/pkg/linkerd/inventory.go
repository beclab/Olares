// Package linkerd bootstraps the standalone control plane on new installations.
package linkerd

import (
	"fmt"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const (
	Name             = "linkerd"
	Namespace        = "os-mesh"
	releaseName      = "meta.helm.sh/release-name"
	releaseNamespace = "meta.helm.sh/release-namespace"
)

// Hooks create PKI separately. Secrets and CRDs must never be ordinary
// resources in this release, including during retries.
var managed = inventory()

func inventory() map[string]unstructured.Unstructured {
	objects := map[string]unstructured.Unstructured{}
	add := func(api, kind, ns, names string) {
		for _, name := range strings.Fields(names) {
			o := unstructured.Unstructured{}
			o.SetAPIVersion(api)
			o.SetKind(kind)
			o.SetName(name)
			o.SetNamespace(ns)
			objects[key(&o)] = o
		}
	}
	const rbac = "rbac.authorization.k8s.io/v1"
	const admission = "admissionregistration.k8s.io/v1"
	const workloads = "linkerd-identity linkerd-destination linkerd-proxy-injector linkerd-pki-guardian"
	add("apps/v1", "Deployment", Namespace, workloads)
	add("v1", "ServiceAccount", Namespace, workloads)
	add("v1", "Service", Namespace, "linkerd-dst linkerd-dst-headless linkerd-identity linkerd-identity-headless linkerd-policy linkerd-policy-validator linkerd-sp-validator linkerd-proxy-injector")
	add("v1", "ConfigMap", Namespace, "linkerd-config")
	add(rbac, "Role", Namespace, "ext-namespace-metadata-linkerd-config remote-discovery linkerd-pki-guardian")
	add(rbac, "RoleBinding", Namespace, "linkerd-destination-remote-discovery linkerd-pki-guardian")
	add(rbac, "ClusterRole", "", "linkerd-os-mesh-destination linkerd-policy linkerd-os-mesh-identity linkerd-os-mesh-proxy-injector")
	add(rbac, "ClusterRoleBinding", "", "linkerd-os-mesh-destination linkerd-destination-policy linkerd-os-mesh-identity linkerd-os-mesh-proxy-injector")
	add(admission, "MutatingWebhookConfiguration", "", "linkerd-proxy-injector-webhook-config")
	add(admission, "ValidatingWebhookConfiguration", "", "linkerd-sp-validator-webhook-config linkerd-policy-validator-webhook-config")
	return objects
}

func key(o *unstructured.Unstructured) string {
	return o.GetKind() + "/" + o.GetNamespace() + "/" + o.GetName()
}

type resources map[string]*unstructured.Unstructured

func collect(manifest string) (resources, error) {
	out := resources{}
	for _, raw := range releaseutil.SplitManifests(manifest) {
		var o unstructured.Unstructured
		if err := yaml.Unmarshal([]byte(raw), &o); err != nil {
			return nil, fmt.Errorf("invalid Linkerd resource")
		}
		if o.GetKind() == "" {
			continue
		}
		k := key(&o)
		want, ok := managed[k]
		if !ok || o.GetAPIVersion() != want.GetAPIVersion() || out[k] != nil || o.GetAnnotations()["helm.sh/hook"] != "" {
			return nil, fmt.Errorf("unexpected or duplicate Linkerd resource %s", k)
		}
		out[k] = &o
	}
	if len(out) != len(managed) {
		return nil, fmt.Errorf("incomplete Linkerd inventory: %d of %d objects", len(out), len(managed))
	}
	return out, nil
}

func render(ch *chart.Chart) (resources, error) {
	if ch.Name() != Name {
		return nil, fmt.Errorf("unexpected Linkerd chart")
	}
	v, err := chartutil.ToRenderValues(ch, nil, chartutil.ReleaseOptions{Name: Name, Namespace: Namespace, IsInstall: true, Revision: 1}, chartutil.DefaultCapabilities)
	if err != nil {
		return nil, err
	}
	files, err := engine.Render(ch, v)
	if err != nil {
		return nil, err
	}
	// Missing pre-install hooks can leave a deployed release with no CA.
	hooks := map[string]string{}
	for _, kind := range []string{"ServiceAccount", "Role", "RoleBinding", "Job"} {
		hooks[kind+"/"+Namespace+"/linkerd-pki-init"] = "pre-install, pre-upgrade"
		hooks[kind+"/"+Namespace+"/linkerd-webhook-certgen"] = "post-install, post-upgrade"
	}
	for _, kind := range []string{"ClusterRole", "ClusterRoleBinding"} {
		hooks[kind+"//linkerd-webhook-certgen"] = "post-install, post-upgrade"
	}
	var main []string
	for _, s := range files {
		for _, raw := range releaseutil.SplitManifests(s) {
			var h releaseutil.SimpleHead
			if err := yaml.Unmarshal([]byte(raw), &h); err != nil {
				return nil, err
			}
			if h.Metadata != nil && h.Metadata.Annotations["helm.sh/hook"] != "" {
				var hook unstructured.Unstructured
				if err := yaml.Unmarshal([]byte(raw), &hook); err != nil {
					return nil, fmt.Errorf("invalid Linkerd hook")
				}
				k := key(&hook)
				if hooks[k] != h.Metadata.Annotations["helm.sh/hook"] {
					return nil, fmt.Errorf("unexpected Linkerd hook %s", k)
				}
				delete(hooks, k)
				continue
			}
			main = append(main, raw)
		}
	}
	if len(hooks) > 0 {
		return nil, fmt.Errorf("incomplete Linkerd certificate hooks")
	}
	return collect(strings.Join(main, "\n---\n"))
}
