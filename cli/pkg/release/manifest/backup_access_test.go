package manifest

import (
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/internal/meshtest"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func backupLookup() meshtest.Lookup {
	entry := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "olares-entry-release", "namespace": "os-framework",
			"annotations": map[string]any{"access.olares.io/installation": "release-uid", "meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"}},
		"data": map[string]any{"proxyImage": "beclab/l4-bfl-proxy@sha256:" + strings.Repeat("a", 64)}}}
	return meshtest.NewLookup(meshtest.Namespace("release-uid"), entry)
}

func TestBackupIntegrationGrants(t *testing.T) {
	const framework = "os-framework"
	backup := rbac.Subject{Kind: "ServiceAccount", Name: "backup-cluster-view", Namespace: framework}
	for _, tenant := range []string{"", "alice", "bob"} {
		ns, file := framework, "backup-server/.olares/config/cluster/deploy/backup_server.yaml"
		values := map[string]any{"rootPath": "/olares", "backup": map[string]any{}}
		tokenRole, account := "backup-integration-token", backup.Name
		role := "backend:framework:backup-provider"
		paths := []string{"/olares/integration/native/api/account/list", "/olares/integration/native/api/account/retrieve"}
		if tenant != "" {
			ns, file = "user-space-"+tenant, "bfl/.olares/config/launcher/templates/bfl_deploy.yaml"
			values["bfl"] = map[string]any{"username": tenant}
			values["trafficEntry"] = map[string]any{"proxyImage": "beclab/l4-bfl-proxy@sha256:" + strings.Repeat("a", 64)}
			tokenRole, account = "backup-password-token", "backup-password-reader"
			role = ns + ":backup-password"
			paths = []string{"/olares/integration/native/tenant/" + tenant + "/backup-password"}
		}
		raw, err := os.ReadFile("../../../../framework/" + file)
		if err != nil {
			t.Fatal(err)
		}
		c := &chart.Chart{Metadata: &chart.Metadata{Name: "backup"}, Templates: []*chart.File{{Name: "templates/service.yaml", Data: raw}}}
		if tenant != "" {
			wrong, err := chartutil.ToRenderValues(c, values, chartutil.ReleaseOptions{Namespace: "user-space-other"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = engine.RenderWithClientProvider(c, wrong, backupLookup()); err == nil || !strings.Contains(err.Error(), "requires the tenant namespace") {
				t.Fatalf("wrong tenant accepted or unexpected error: %v", err)
			}
		}
		vals, err := chartutil.ToRenderValues(c, values, chartutil.ReleaseOptions{Namespace: ns}, nil)
		if err != nil {
			t.Fatal(err)
		}
		rendered, err := engine.RenderWithClientProvider(c, vals, backupLookup())
		if err != nil {
			t.Fatal(err)
		}
		decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(rendered["backup/templates/service.yaml"]), 4096)
		seen := map[string]bool{}
		for {
			var obj struct {
				Kind                         string
				Metadata                     meta.ObjectMeta
				Subjects                     []rbac.Subject
				RoleRef                      rbac.RoleRef
				Rules                        []rbac.PolicyRule
				AutomountServiceAccountToken *bool
				Spec                         struct{ Template core.PodTemplateSpec }
			}
			if err := decoder.Decode(&obj); err == io.EOF {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			name := obj.Metadata.Name
			switch obj.Kind {
			case "Deployment":
				if name != "backup" {
					continue
				}
				pod := obj.Spec.Template
				if pod.Spec.ServiceAccountName != backup.Name || pod.Labels["tier"] != "backup" ||
					pod.Annotations["linkerd.io/inject"] != "enabled" || pod.Annotations["config.linkerd.io/default-inbound-policy"] != "deny" ||
					len(pod.Spec.Containers) != 2 || pod.Spec.Containers[0].Image != pod.Spec.Containers[1].Image ||
					!strings.HasPrefix(pod.Spec.Containers[0].Image, "beclab/backup-server@sha256:") {
					t.Fatal("backup must use the same pinned native image and an outbound-only mesh identity")
				}
				seen["workload"] = true
			case "ServiceAccount":
				if name == account && obj.Metadata.Namespace == ns {
					seen["account"] = tenant == "" || obj.AutomountServiceAccountToken != nil && !*obj.AutomountServiceAccountToken
				}
			case "Role":
				if name == tokenRole && obj.Metadata.Namespace == ns {
					seen["token"] = reflect.DeepEqual(obj.Rules, []rbac.PolicyRule{{APIGroups: []string{""}, Resources: []string{"serviceaccounts/token"}, ResourceNames: []string{account}, Verbs: []string{"create"}}})
				}
			case "RoleBinding":
				if obj.RoleRef.Name == tokenRole && obj.Metadata.Namespace == ns {
					seen["issuer"] = obj.RoleRef.Kind == "Role" && slices.Equal(obj.Subjects, []rbac.Subject{backup})
				}
			case "ClusterRole":
				if name != role {
					continue
				}
				for _, rule := range obj.Rules {
					if slices.Contains(rule.Resources, "serviceaccounts/token") || slices.Contains(rule.Resources, "*") {
						t.Fatal("cluster-wide token issuance")
					}
					if len(rule.NonResourceURLs) > 0 {
						if !slices.Equal(rule.NonResourceURLs, paths) || !slices.Equal(rule.Verbs, []string{"post"}) {
							t.Fatalf("unexpected grant %v", rule)
						}
						seen["paths"] = true
					}
				}
			case "ClusterRoleBinding":
				if obj.RoleRef.Name == role {
					seen["reader"] = obj.RoleRef.Kind == "ClusterRole" && slices.Equal(obj.Subjects, []rbac.Subject{{Kind: "ServiceAccount", Name: account, Namespace: ns}})
				}
				if obj.RoleRef.Name == "backend:integration-provider-svc-account" && slices.Contains(obj.Subjects, backup) {
					t.Fatal("legacy provider grant")
				}
			}
		}
		if !seen["account"] || !seen["token"] || !seen["issuer"] || !seen["paths"] || !seen["reader"] || tenant == "" && !seen["workload"] {
			t.Fatalf("invalid grants in %s: %v", ns, seen)
		}
	}
}
