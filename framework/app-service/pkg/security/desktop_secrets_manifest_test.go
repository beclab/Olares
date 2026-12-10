package security

import (
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestDesktopSecretReleaseRendering(t *testing.T) {
	const space = "user-space-alice"
	values := map[string]any{"bfl": map[string]any{"username": "alice"}, "userspace": map[string]any{"appCache": "/cache", "appData": "/app", "userData": "/user"}}
	scheme := runtime.NewScheme()
	require.NoError(t, core.AddToScheme(scheme))
	user := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "iam.kubesphere.io/v1alpha2", "kind": "User", "metadata": map[string]any{"name": "alice", "uid": "user-first", "creationTimestamp": "2026-01-03T00:00:00Z"}}}
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: space, UID: "ns-first"}}
	catalog := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "olares-framework-policy", Namespace: "os-framework"}, Data: map[string]string{"inventory": `{"directAuth":true}`}}
	for _, direct := range []bool{false, true} {
		var live []runtime.Object
		if direct {
			live = append(live, catalog)
		}
		kube := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, live...)}
		docs, err := renderMeshWithCluster(t, "system-apps", space, true, values, kube, "../../../../apps/.olares/config/user/helm-charts/system-apps/templates/olares-app.yaml")
		require.NoError(t, err)
		alias := docs["Service/desktop-secrets"]
		containers, _, _ := unstructured.NestedFieldNoCopy(docs["Deployment/olares-app-deployment"], "spec", "template", "spec", "containers")
		var url string
		for _, c := range containers.([]any) {
			if c.(map[string]any)["name"] != "user-service" {
				continue
			}
			for _, e := range c.(map[string]any)["env"].([]any) {
				env := e.(map[string]any)
				if env["name"] == "OLARES_DESKTOP_SECRETS_URL" {
					url = env["value"].(string)
				}
			}
		}
		if direct {
			require.Equal(t, "http://desktop-secrets."+space+":8080", url)
			require.Equal(t, "infisical-service.os-protected.svc.cluster.local", alias["spec"].(map[string]any)["externalName"])
		} else {
			require.Empty(t, url)
			require.Nil(t, alias)
		}
	}
	const file = "../../../infisical/.olares/config/user/helm-charts/infisical/templates/traffic-policy-enrollment.yaml"
	kube := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, ns, user, catalog)}
	docs, err := renderMeshWithCluster(t, "infisical", space, false, values, kube, file)
	require.NoError(t, err)
	binding := docs["RoleBinding/olares-mesh-infisical-alice"]
	uid, _, _ := unstructured.NestedString(binding, "metadata", "annotations", "traffic.olares.io/user-uid")
	require.Equal(t, "user-first", uid)
	ref, _, _ := unstructured.NestedSlice(binding, "metadata", "ownerReferences")
	require.Equal(t, "ns-first", ref[0].(map[string]any)["uid"])
	for _, tc := range []struct {
		name, previousUser, namespaceUID, created string
		allowed                                   bool
	}{
		{"existing enrollment", "user-first", "ns-first", "2026-01-03T00:00:00Z", true},
		{"legacy migration", "", "ns-first", "2026-01-04T00:00:00Z", true},
		{"recreated user", "user-old", "ns-first", "2026-01-04T00:00:00Z", false},
		{"recreated namespace", "user-first", "ns-old", "2026-01-04T00:00:00Z", false},
		{"unbound previous user", "", "ns-first", "2026-01-02T00:00:00Z", false},
		{"ambiguous creation time", "", "ns-first", "2026-01-03T00:00:00Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding", "metadata": map[string]any{
				"name": "olares-mesh-infisical-alice", "namespace": "os-protected", "creationTimestamp": tc.created,
				"annotations":     map[string]any{"traffic.olares.io/user-uid": tc.previousUser},
				"ownerReferences": []any{map[string]any{"apiVersion": "v1", "kind": "Namespace", "name": space, "uid": tc.namespaceUID}},
			}}}
			kube := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, ns, user, prior, catalog)}
			_, err := renderMeshWithCluster(t, "infisical", space, false, values, kube, file)
			if tc.allowed {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "earlier tenant incarnation")
			}
		})
	}

}
