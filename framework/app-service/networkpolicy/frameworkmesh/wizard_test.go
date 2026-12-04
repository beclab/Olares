package frameworkmesh

import (
	"reflect"
	"testing"
)

func TestWizardBrowserOnlyOnDedicatedDenyListener(t *testing.T) {
	objects := WizardObjects("user-space-alice")
	expected := map[string]any{
		"Server/wizard-http":                 map[string]any{"podSelector": map[string]any{"matchLabels": map[string]any{"app": "wizard"}}, "port": int64(80), "accessPolicy": "deny", "proxyProtocol": "HTTP/1"},
		"HTTPRoute/wizard-browser":           map[string]any{"parentRefs": []any{map[string]any{"group": "policy.linkerd.io", "kind": "Server", "name": "wizard-http"}}, "rules": []any{map[string]any{"matches": []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/"}}}}}},
		"AuthorizationPolicy/wizard-browser": map[string]any{"targetRef": map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": "wizard-browser"}, "requiredAuthenticationRefs": []any{}},
	}
	for _, o := range objects {
		key := o.GetKind() + "/" + o.GetName()
		if o.GetNamespace() != "user-space-alice" || !reflect.DeepEqual(expected[key], o.Object["spec"]) {
			t.Fatal(key, o.Object)
		}
		delete(expected, key)
	}
	if len(expected) != 0 {
		t.Fatal("missing Wizard resources", expected)
	}
}
