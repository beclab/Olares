// Package meshtest supplies live-object fixtures for Helm lookup tests.
package meshtest

import (
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/fake"
)

const namespace = "os-app-access"
const executor = "olares-traffic-policy-controller"

func Namespace(uid string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": namespace, "uid": uid,
			"labels":      map[string]any{"access.olares.io/managed": "true", "pod-security.kubernetes.io/enforce": "restricted"},
			"annotations": map[string]any{"access.olares.io/controller-owner": executor}}}}
}

func ControllerNamespace(uid, account string) *unstructured.Unstructured {
	ns := Namespace(uid)
	a := ns.GetAnnotations()
	a["access.olares.io/executor-uid"] = account
	ns.SetAnnotations(a)
	return ns
}

func Status(uid string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "traffic-policy-status", "namespace": namespace,
			"annotations": map[string]any{"access.olares.io/network-installation": uid, "meta.helm.sh/release-name": "traffic-policy-controller", "meta.helm.sh/release-namespace": namespace}}}}
}

func Account(uid, account string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": executor, "namespace": namespace, "uid": account,
			"annotations": map[string]any{"access.olares.io/network-installation": uid, "access.olares.io/controller-owner": executor}}}}
}

type Lookup struct{ dynamic.Interface }

func NewLookup(objects ...runtime.Object) Lookup {
	return Lookup{fake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)}
}

func (c Lookup) GetClientFor(apiVersion, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	gvr, _ := meta.UnsafeGuessKindToResource(schema.FromAPIVersionAndKind(apiVersion, kind))
	return c.Resource(gvr), kind != "Namespace" && kind != "CustomResourceDefinition", nil
}
