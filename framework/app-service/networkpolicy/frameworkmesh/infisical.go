package frameworkmesh

import (
	"fmt"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"reflect"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// SecretsReceiver controls the two shared, non-tenant callers of Infisical.
// The provider route is owned by the shared release, but its grants belong
// exclusively to legacy tenant releases.
func SecretsReceiver(name string, read func(string, string) (*unstructured.Unstructured, error)) bool {
	objects := InfisicalObjects(false)
	var expected []unstructured.Unstructured
	for _, o := range objects {
		if o.GetKind() == "Server" || o.GetName() == name {
			expected = append(expected, o)
		}
	}
	return len(expected) == 4 && checkReceiver(vaultServer, expected, read) == nil
}

const EventsRoute = "infisical-user-events"
const IntegrationReaderRoute = "infisical-integration-secrets"
const ProviderRoute = "infisical-provider-secrets"

// InfisicalObjects builds a single deny listener. No wildcard-host provider
// route is present on a direct install. The reader has a separate authority.
func InfisicalObjects(legacy bool) []unstructured.Unstructured {
	server := listener(vaultServer)
	objects := []unstructured.Unstructured{server}
	for _, name := range []string{EventsRoute, ProviderRoute, IntegrationReaderRoute} {
		if name == ProviderRoute && !legacy {
			continue
		}
		var matches []any
		for _, op := range rules.Operations(name) {
			matches = append(matches, httpMatch(op.Method, op.Path, op.PathType, ""))
		}
		if len(matches) == 0 {
			continue
		}
		account := serviceAccount("os-framework", "tapr-sysevent")
		if name == IntegrationReaderRoute {
			account = serviceAccount("os-protected", "integration")
		}
		grant := routeObjects(vaultServer, name, matches, []any{account})
		switch name {
		case IntegrationReaderRoute:
			grant[0].Object["spec"].(map[string]any)["hostnames"] = []any{"infisical-integration-reader.os-protected"}
		case ProviderRoute:
			grant = grant[:1]
		}
		objects = append(objects, grant...)
	}
	for i := range objects {
		objects[i].SetNamespace("os-protected")
	}
	return objects
}

// Check the receiver as a set; each individual source must own exactly its
// reviewed routes and identities. Never adopt a duplicate or a broader match.
func ValidateInfisical(objects []unstructured.Unstructured, legacy bool) error {
	expected := InfisicalObjects(legacy)
	if len(objects) != len(expected) {
		return fmt.Errorf("incomplete Infisical listener")
	}
	for _, want := range expected {
		if !slices.ContainsFunc(objects, func(o unstructured.Unstructured) bool {
			return o.GroupVersionKind() == want.GroupVersionKind() && o.GetName() == want.GetName() && o.GetNamespace() == want.GetNamespace() && reflect.DeepEqual(o.Object["spec"], want.Object["spec"])
		}) {
			return fmt.Errorf("unexpected Infisical %s %s", want.GetKind(), want.GetName())
		}
	}
	return nil
}

func ProviderSecretsReceiver(tenant string, read func(string, string) (*unstructured.Unstructured, error)) bool {
	if !validTenant(tenant) {
		return false
	}
	name := "infisical-" + tenant
	var expected []unstructured.Unstructured
	for _, o := range InfisicalObjects(true) {
		if o.GetKind() == "Server" || o.GetName() == ProviderRoute {
			expected = append(expected, o)
		}
	}
	if len(expected) != 2 {
		return false
	}
	grant := ActivationObjects(vaultServer, ProviderRoute, name, nil, []map[string]string{{"namespace": "user-system-" + tenant, "name": "bytetrade-sys-ops"}}, false)
	for i := range grant {
		grant[i].SetNamespace("os-protected")
	}
	return checkReceiver(vaultServer, append(expected, grant...), read) == nil
}
