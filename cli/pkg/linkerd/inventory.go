// Package linkerd installs the control plane and transfers the original
// os-framework objects without recreating their service or workload identities.
package linkerd

import (
	"fmt"
	"sort"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/releaseutil"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const (
	Name             = "linkerd"
	Namespace        = "os-mesh"
	framework        = "os-framework"
	releaseName      = "meta.helm.sh/release-name"
	releaseNamespace = "meta.helm.sh/release-namespace"
	keep             = "helm.sh/resource-policy"
)

// Only these objects are shared with the old release. In particular, neither
// chart hooks nor PKI material, CRDs, the namespace or Prometheus RBAC transfer.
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

// Framework manifests contain other applications and potentially credentials.
// Decode only object identities until the allowlist matches.
func collect(manifest string, shared bool) (resources, error) {
	out := resources{}
	for _, raw := range releaseutil.SplitManifests(manifest) {
		var id struct {
			APIVersion string
			Kind       string
			Metadata   struct{ Name, Namespace string }
		}
		if err := yaml.Unmarshal([]byte(raw), &id); err != nil {
			return nil, fmt.Errorf("invalid Helm resource header")
		}
		if id.Kind == "" {
			continue
		}
		k := id.Kind + "/" + id.Metadata.Namespace + "/" + id.Metadata.Name
		want, ok := managed[k]
		if !ok && shared {
			continue
		}
		if !ok || id.APIVersion != want.GetAPIVersion() || out[k] != nil {
			return nil, fmt.Errorf("unexpected or duplicate Linkerd resource %s", k)
		}
		var o unstructured.Unstructured
		if err := yaml.Unmarshal([]byte(raw), &o); err != nil {
			return nil, fmt.Errorf("invalid resource %s", k)
		}
		if o.GetAnnotations()["helm.sh/hook"] != "" {
			return nil, fmt.Errorf("unexpected hook %s", k)
		}
		out[k] = &o
	}
	if len(out) != len(managed) && !(shared && len(out) == 0) {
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
	return collect(strings.Join(main, "\n---\n"), false)
}

// The old desired state is only a three-way patch base. Do not publish
// an intermediate release or treat the old CA placeholder as desired state.
func patchBase(c kube.Interface, old resources) (kube.ResourceList, error) {
	var docs []string
	for _, o := range old {
		copy := o.DeepCopy()
		if strings.HasSuffix(copy.GetKind(), "WebhookConfiguration") {
			hooks, ok, err := unstructured.NestedSlice(copy.Object, "webhooks")
			if !ok || err != nil || len(hooks) != 1 {
				return nil, fmt.Errorf("invalid webhook %s", key(copy))
			}
			hook, _ := hooks[0].(map[string]any)
			unstructured.RemoveNestedField(hook, "clientConfig", "caBundle")
			copy.Object["webhooks"] = hooks
		}
		raw, err := yaml.Marshal(copy.Object)
		if err != nil {
			return nil, err
		}
		docs = append(docs, string(raw))
	}
	sort.Strings(docs)
	return c.Build(strings.NewReader(strings.Join(docs, "---\n")), false)
}
