package utils

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"helm.sh/helm/v3/pkg/kube"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"k8s.io/cli-runtime/pkg/resource"
	"k8s.io/client-go/rest"
	restfake "k8s.io/client-go/rest/fake"
)

func TestHelmNamespaceTrafficGroupHandoff(t *testing.T) {
	t.Setenv("HELM_DRIVER", "memory")
	tests := []struct {
		name, namespace, oldGroup, desiredGroup, liveGroup, wantGroup string
		unprotected, threeWay, force                                  bool
	}{
		{name: "stock Helm deletes omitted label", namespace: "os-network", oldGroup: "l4", liveGroup: "l4", unprotected: true},
		{name: "settings upgrades before controller", namespace: "os-network", oldGroup: "l4", liveGroup: "l4", wantGroup: "l4"},
		{name: "settings preserves a newer controller value", namespace: "os-network", oldGroup: "legacy", liveGroup: "l4", wantGroup: "l4"},
		{name: "retry preserves gateway group", namespace: "os-gateway", liveGroup: "gateway", wantGroup: "gateway"},
		{name: "preserve mesh group from pre-handoff release", namespace: "os-mesh", oldGroup: "mesh", liveGroup: "mesh", wantGroup: "mesh"},
		{name: "framework upgrades before controller", namespace: "os-app-access", oldGroup: "mesh", liveGroup: "mesh", wantGroup: "mesh"},
		{name: "rollback preserves controller value", namespace: "os-app-access", desiredGroup: "legacy", liveGroup: "mesh", wantGroup: "mesh"},
		{name: "rollback leaves missing group for controller", namespace: "os-app-access", desiredGroup: "mesh"},
		{name: "three-way update preserves group", namespace: "os-mesh", oldGroup: "mesh", liveGroup: "mesh", wantGroup: "mesh", threeWay: true},
		{name: "force replacement fails before API requests", namespace: "os-mesh", oldGroup: "mesh", liveGroup: "mesh", force: true},
		{name: "unrelated namespace uses standard Helm behavior", namespace: "other", oldGroup: "app", liveGroup: "app"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, _, err := InitConfig(&rest.Config{}, "default")
			if err != nil {
				t.Fatal(err)
			}
			helmClient := cfg.KubeClient
			if tt.unprotected {
				helmClient = helmClient.(*trafficGroupHelmClient).Client
			}
			newNamespace := func(group, revision string) *corev1.Namespace {
				ns := &corev1.Namespace{
					TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"},
					ObjectMeta: metav1.ObjectMeta{Name: tt.namespace, Labels: map[string]string{"helm-label": revision}},
				}
				if group != "" {
					ns.Labels["traffic.olares.io/group"] = group
				}
				return ns
			}
			live := newNamespace(tt.liveGroup, "old")
			live.Labels["live-label"] = "keep"
			liveJSON, err := json.Marshal(live)
			if err != nil {
				t.Fatal(err)
			}
			requests, patches := 0, 0
			api := &restfake.RESTClient{
				NegotiatedSerializer: resource.UnstructuredPlusDefaultContentConfig().NegotiatedSerializer,
				Client: restfake.CreateHTTPClient(func(req *http.Request) (*http.Response, error) {
					requests++
					if req.URL.Path != "/namespaces/"+tt.namespace {
						return nil, fmt.Errorf("unexpected request path %s", req.URL.Path)
					}
					switch req.Method {
					case http.MethodGet:
					case http.MethodPatch:
						if got := req.Header.Get("Content-Type"); got != string(types.StrategicMergePatchType) {
							return nil, fmt.Errorf("unexpected patch type %s", got)
						}
						patch, err := io.ReadAll(req.Body)
						if err != nil {
							return nil, err
						}
						if !tt.unprotected && tt.namespace != "other" && bytes.Contains(patch, []byte(`"traffic.olares.io/group"`)) {
							return nil, fmt.Errorf("Helm patch includes the controller-managed label")
						}
						liveJSON, err = strategicpatch.StrategicMergePatch(liveJSON, patch, corev1.Namespace{})
						if err != nil {
							return nil, err
						}
						patches++
					default:
						return nil, fmt.Errorf("unexpected request method %s", req.Method)
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(bytes.NewReader(liveJSON)),
					}, nil
				}),
			}
			mapping := &meta.RESTMapping{
				Resource:         corev1.SchemeGroupVersion.WithResource("namespaces"),
				GroupVersionKind: corev1.SchemeGroupVersion.WithKind("Namespace"),
				Scope:            meta.RESTScopeRoot,
			}
			resourceList := func(ns *corev1.Namespace) kube.ResourceList {
				t.Helper()
				object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(ns)
				if err != nil {
					t.Fatal(err)
				}
				return kube.ResourceList{{
					Name: ns.Name, Mapping: mapping, Client: api, Object: &unstructured.Unstructured{Object: object},
				}}
			}
			original := resourceList(newNamespace(tt.oldGroup, "old"))
			target := resourceList(newNamespace(tt.desiredGroup, "new"))
			update := helmClient.Update
			if tt.threeWay {
				update = helmClient.(kube.InterfaceThreeWayMerge).UpdateThreeWayMerge
			}
			_, err = update(original, target, tt.force)
			if tt.force {
				if err == nil || requests != 0 {
					t.Fatalf("force replacement must fail before contacting the API, got %v after %d requests", err, requests)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var updated corev1.Namespace
			if err := json.Unmarshal(liveJSON, &updated); err != nil {
				t.Fatal(err)
			}
			if got, exists := updated.Labels["traffic.olares.io/group"]; got != tt.wantGroup || exists != (tt.wantGroup != "") {
				t.Errorf("traffic group = %q (present: %t), want %q", got, exists, tt.wantGroup)
			}
			if patches != 1 || updated.Labels["helm-label"] != "new" || updated.Labels["live-label"] != "keep" {
				t.Errorf("expected Helm to update its own label and keep the live label, got %v after %d patches", updated.Labels, patches)
			}
		})
	}
}
