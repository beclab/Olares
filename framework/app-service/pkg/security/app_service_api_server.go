package security

import (
	"reflect"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var AppServiceAPIServerGVK = schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"}

// IsStrictAppServiceAPIServer verifies the listener protected by scoped proxy ingress policies.
func IsStrictAppServiceAPIServer(server *unstructured.Unstructured) bool {
	if server == nil || server.GetNamespace() != "os-framework" || server.GetName() != "app-service-api" ||
		server.GetDeletionTimestamp() != nil {
		return false
	}
	port, _, _ := unstructured.NestedInt64(server.Object, "spec", "port")
	access, _, _ := unstructured.NestedString(server.Object, "spec", "accessPolicy")
	protocol, _, _ := unstructured.NestedString(server.Object, "spec", "proxyProtocol")
	selector, _, _ := unstructured.NestedMap(server.Object, "spec", "podSelector")
	return port == 6755 && access == "deny" && protocol == "HTTP/1" && reflect.DeepEqual(selector,
		map[string]any{"matchLabels": map[string]any{"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required"}})
}
