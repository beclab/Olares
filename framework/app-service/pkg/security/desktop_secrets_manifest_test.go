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

func TestDesktopDirectDependenciesReleaseRendering(t *testing.T) {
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
		require.Nil(t, docs["Service/desktop-secrets"])
		containers, _, _ := unstructured.NestedFieldNoCopy(docs["Deployment/olares-app-deployment"], "spec", "template", "spec", "containers")
		urls := make(map[string]string)
		for _, c := range containers.([]any) {
			if c.(map[string]any)["name"] != "user-service" {
				continue
			}
			for _, e := range c.(map[string]any)["env"].([]any) {
				env := e.(map[string]any)
				switch env["name"] {
				case "OLARES_DESKTOP_SECRETS_URL", "OLARES_DESKTOP_BFL_URL":
					urls[env["name"].(string)] = env["value"].(string)
				}
			}
		}
		if direct {
			require.Equal(t, map[string]string{
				"OLARES_DESKTOP_SECRETS_URL": "http://infisical-service.os-protected:8080",
				"OLARES_DESKTOP_BFL_URL":     "http://bfl." + space + ":80",
			}, urls)
		} else {
			require.Empty(t, urls)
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

func TestDesktopSecretCompatibilityServices(t *testing.T) {
	const root = "../../../infisical/.olares/config/"
	scheme := runtime.NewScheme()
	require.NoError(t, core.AddToScheme(scheme))
	for _, mode := range []string{"absent", "legacy", "direct"} {
		t.Run(mode, func(t *testing.T) {
			var objects []runtime.Object
			if mode != "absent" {
				inventory := `{"directAuth":false}`
				if mode == "direct" {
					inventory = `{"directAuth":true}`
				}
				objects = append(objects, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "olares-framework-policy", Namespace: "os-framework"}, Data: map[string]string{"inventory": inventory}})
			}
			kube := activationLookupClient{dynamicfake.NewSimpleDynamicClient(scheme, objects...)}
			framework, err := renderMeshWithCluster(t, "os-framework", "os-framework", false, map[string]any{}, kube, root+"cluster/deploy/infisical_deploy.yaml")
			require.NoError(t, err)
			const name = "infisical-desktop-compat"
			service := framework["Service/"+name]
			for _, tenant := range []string{"alice", "bob"} {
				values := map[string]any{"bfl": map[string]any{"username": tenant}}
				resources, err := renderMeshWithCluster(t, "infisical", "user-space-"+tenant, false, values, kube, root+"user/helm-charts/infisical/templates/infisical_deploy.yaml")
				require.NoError(t, err)
				alias := resources["Service/secret"]
				if mode != "direct" {
					require.Nil(t, alias)
					require.Nil(t, service)
					continue
				}
				require.NotNil(t, alias)
				require.NotNil(t, service)
				require.Equal(t, "user-system-"+tenant, alias["metadata"].(map[string]any)["namespace"])
				require.Equal(t, "os-protected", service["metadata"].(map[string]any)["namespace"])
				require.Equal(t, map[string]any{
					"type": "ExternalName", "externalName": name + ".os-protected.svc.cluster.local",
					"ports": []any{map[string]any{"name": "http-vault", "port": 28080, "protocol": "TCP"}},
				}, alias["spec"])
				require.Equal(t, map[string]any{
					"type":     "ClusterIP",
					"selector": map[string]any{"app": "infisical", "traffic.olares.io/platform-mesh": "true", "linkerd.io/control-plane-ns": "os-mesh"},
					"ports":    []any{map[string]any{"name": "http-vault", "port": 28080, "targetPort": 8080, "protocol": "TCP"}},
				}, service["spec"])
			}
		})
	}
}
