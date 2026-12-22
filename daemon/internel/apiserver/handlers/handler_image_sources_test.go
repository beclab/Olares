package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/beclab/Olares/daemon/internel/apiserver/server"
	"github.com/beclab/Olares/daemon/pkg/cluster/inventory"
	"github.com/beclab/Olares/daemon/pkg/containerd"
	"github.com/beclab/Olares/daemon/pkg/utils"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
)

type imageSourcePeer func(*http.Request) (*http.Response, error)

func (f imageSourcePeer) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func callImageAPI(t *testing.T, method, path, body string, want int) map[string]any {
	t.Helper()
	req := httptest.NewRequest(method, "/containerd/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(AUTH_HEADER, testToken)
	res, err := server.API.App.Test(req, 5000)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d (%s), %v", method, path, res.StatusCode, want, raw, err)
	}
	if strings.Contains(string(raw), "sensitive") {
		t.Fatal("response leaked private fields")
	}
	var envelope map[string]any
	if json.Unmarshal(raw, &envelope) != nil || envelope["code"] != float64(want) {
		t.Fatal("invalid envelope", string(raw))
	}
	return envelope
}

func TestImageSourceRoutesRequireMasterAndAdmin(t *testing.T) {
	for _, role := range []string{"worker", "user"} {
		t.Run(role, func(t *testing.T) {
			directoryMustNotBeRead(t)
			asAuthorizedUser(t)
			if role == "worker" {
				asWorker(t)
			} else {
				asMaster(t)
				validateAccessToken = func(string) (bool, *utils.ValidToken, error) { return true, &utils.ValidToken{Username: "test"}, nil }
			}
			for method, paths := range map[string][]string{
				"GET":    {"registry/sync", "registry/configs/docker.io", "nodes/a/images/"},
				"PUT":    {"registry/configs/docker.io"},
				"DELETE": {"registry/configs/docker.io", "nodes/a/images/foo"},
				"POST":   {"registry/configs/docker.io/test", "registry/configs/docker.io/retry", "nodes/a/images/prune", "nodes/a/images/prune/preview"},
			} {
				for _, path := range paths {
					callImageAPI(t, method, path, "{}", 403)
				}
			}
			if role == "user" {
				callImageAPI(t, "POST", "node-action", "{}", 403)
			}
		})
	}
}

func TestImagePruneRequiresRevision(t *testing.T) {
	asAuthorizedUser(t)
	asMaster(t)
	directoryMustNotBeRead(t)
	for _, body := range []string{"", "{", "{}", `{"revision":" "}`, `{"revision":42}`, `{"revision":null}`} {
		callImageAPI(t, "POST", "nodes/a/images/prune", body, 400)
	}
	// A peer must also reject an unversioned operation before opening CRI.
	callImageAPI(t, "POST", "node-action", `{"action":"preview"}`, 400)
	callImageAPI(t, "POST", "node-action", `{"action":"prune"}`, 400)
	callImageAPI(t, "POST", "node-action", `{"action":"prune-confirmed","targetNode":"a"}`, 400)
	callImageAPI(t, "POST", "node-action", `{"action":"prune-confirmed","revision":"sha256:abc"}`, 400)
}

func TestImageSourceThreeNodeHTTP(t *testing.T) {
	asMaster(t)
	asAuthorizedUser(t)
	nodes := []inventory.Node{
		{NodeName: "master", IsSelf: true, Role: inventory.RoleMaster, IP: "192.0.2.1", Ready: true},
		{NodeName: "worker-a", IP: "192.0.2.2", Ready: true},
		{NodeName: "worker-b", IP: "192.0.2.3", Ready: false},
	}
	withNodeDirectory(t, func(context.Context) ([]inventory.Node, error) { return nodes, nil })
	prev, known, client := http.DefaultClient, knownImageSource, imageSourceClient
	t.Cleanup(func() { http.DefaultClient = prev; knownImageSource = known; imageSourceClient = client })
	kube := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "olares-containerd-mirrors", Namespace: "os-platform"},
		Data:       map[string][]byte{"mirrors.json": []byte(`{}`)},
	})
	imageSourceClient = func() (kubernetes.Interface, error) { return kube, nil }
	knownImageSource = func(_ context.Context, name string) error {
		if name != "registry.example:5000" {
			t.Errorf("unexpected host %s", name)
		}
		return nil
	}
	var mu sync.Mutex
	var calls []string
	http.DefaultClient = &http.Client{Transport: imageSourcePeer(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		var op nodeRegistryRequest
		if json.Unmarshal(raw, &op) != nil || req.URL.Path != "/containerd/node-action" || req.Header.Get(AUTH_HEADER) != testToken || strings.Contains(string(raw), "sensitive") || strings.Contains(string(raw), "mirror.example") {
			t.Error("unexpected peer request")
		}
		mu.Lock()
		calls = append(calls, req.URL.Hostname()+" "+op.Action+" "+op.Registry)
		mu.Unlock()
		data := "{}"
		status := 200
		switch op.Action {
		case "mirror-status":
			if !strings.HasPrefix(req.URL.Hostname(), "127.") {
				data = `{"errors":{"other.example":"conflict"}}`
			}
		case "test":
			if op.Options == nil || op.Options.Target != "all" || !op.Options.UseSavedAuth {
				t.Error("missing default options")
			}
			data = `[{"type":"upstream","endpoint":"https://registry.example:5000","reachable":true,"http_status":401,"error_code":"auth_required","auth_status":"not_configured"}]`
		case "list":
			data = `[{"id":"sha256:abc","pods":["ns/pod"]}]`
		case "delete":
			if op.Image != "sha256:abc" {
				t.Error("wrong image", op.Image)
			}
			status = 409
		case "prune-preview", "prune-confirmed":
			if op.TargetNode != "worker-a" || req.URL.Hostname() != "192.0.2.2" {
				t.Error("wrong prune target", op.TargetNode, req.URL.Hostname())
			}
			if op.Action == "prune-preview" {
				data = `{"count":1,"size":4096,"revision":"sha256:abc"}`
			} else if op.Revision == "sha256:abc" {
				data = `{"count":1,"size":4096}`
			} else {
				status = 409
			}
		case "reconcile":
			if op.Registry != "registry.example:5000" {
				t.Error("unexpected reconcile scope", op.Registry)
			}
		default:
			t.Error("unknown action", op.Action)
		}
		body := `{"code":200,"data":` + data + `}`
		if status == 409 && op.Action == "prune-confirmed" {
			body = `{"code":409,"message":"prune candidates changed, please preview again"}`
		} else if status == 409 {
			body = `{"code":409,"message":"image is used by: ns/pod"}`
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})}
	const source = "registry/configs/registry.example%3A5000"
	result := callImageAPI(t, "PUT", source, `{"endpoint":["https://mirror.example"]}`, 200)["data"].(map[string]any)
	if _, present := result["managed"]; present {
		t.Fatal("unexpected managed field")
	}
	if result["failedNodes"] != float64(1) || len(result["nodes"].([]any)) != 3 || len(result["endpoint"].([]any)) != 1 {
		t.Fatal(result)
	}
	result = callImageAPI(t, "GET", "registry/sync", "", 200)["data"].(map[string]any)
	if result["failedNodes"] != float64(2) {
		t.Fatal(result)
	}
	result = callImageAPI(t, "GET", source, "", 200)["data"].(map[string]any)
	if result["failedNodes"] != float64(1) {
		t.Fatal(result)
	}
	calls = nil
	result = callImageAPI(t, "POST", source+"/retry", `{"nodeName":"worker-a"}`, 200)["data"].(map[string]any)
	if len(calls) != 1 || calls[0] != "192.0.2.2 reconcile registry.example:5000" || result["issue"] != nil {
		t.Fatal(calls, result)
	}
	callImageAPI(t, "POST", source+"/retry", `{"nodeName":"192.0.2.2"}`, 404)
	callImageAPI(t, "POST", source+"/test", `{"url":"https://unrelated.example"}`, 400)
	result = callImageAPI(t, "POST", source+"/test", "{}", 200)["data"].(map[string]any)
	all := result["nodes"].([]any)
	if len(all) != 3 || all[2].(map[string]any)["node_error"] != "unreachable" || len(all[0].(map[string]any)["results"].([]any)) != 1 {
		t.Fatal(result)
	}
	result = callImageAPI(t, "DELETE", source, "", 200)["data"].(map[string]any)
	if len(result["pendingDeletes"].([]any)) != 1 {
		t.Fatal(result)
	}
	nodes[2].Ready = true
	// The worker's periodic reconciliation already removed the hosts file.
	// A status observation must suffice, even if the worker goes offline again.
	result = callImageAPI(t, "GET", "registry/sync", "", 200)["data"].(map[string]any)
	if len(result["pendingDeletes"].([]any)) != 0 {
		t.Fatal(result)
	}
	nodes[2].Ready = false
	result = callImageAPI(t, "GET", "registry/sync", "", 200)["data"].(map[string]any)
	if len(result["pendingDeletes"].([]any)) != 0 {
		t.Fatal(result)
	}
	const images = "nodes/worker-a/images"
	callImageAPI(t, "GET", images+"/", "", 200)
	callImageAPI(t, "DELETE", images+"/sha256%3Aabc", "", 409)
	result = callImageAPI(t, "POST", images+"/prune/preview", "", 200)["data"].(map[string]any)
	if result["revision"] != "sha256:abc" {
		t.Fatal("missing preview revision", result)
	}
	conflict := callImageAPI(t, "POST", images+"/prune", `{"revision":"sha256:stale"}`, 409)
	if conflict["message"] != "prune candidates changed, please preview again" {
		t.Fatal("lost node conflict", conflict)
	}
	callImageAPI(t, "POST", images+"/prune", `{"revision":"sha256:abc","targetNode":"master","action":"delete"}`, 200)
	callImageAPI(t, "GET", "nodes/unknown/images/", "", 404)
}

func TestDeletionUpdatesRespectScopeAndPriorSuccess(t *testing.T) {
	d := containerd.MirrorDesired{
		Deleted: []string{"a", "b"},
		Pending: map[string][]string{"a": {"w1", "w2"}, "b": {"w1"}},
	}
	nodes := []mirrorNode{{Name: "w1"}, {Name: "w2", Issues: map[string]string{"a": "conflict"}}, {Name: "w3", Error: "unreachable"}}
	changes := deletionUpdates(d, nodes, nodeRegistryRequest{Action: "mirror-status"})
	if len(changes) != 2 || strings.Join(changes["a"], ",") != "w2" || len(changes["b"]) != 0 {
		t.Fatal(changes)
	}
	req := nodeRegistryRequest{Action: "reconcile", Registry: "a", TargetNode: "w1"}
	changes = deletionUpdates(d, nodes[:1], req)
	if len(changes) != 1 || strings.Join(changes["a"], ",") != "w2" || len(d.Pending["a"]) != 2 {
		t.Fatal(changes, d)
	}
	d.Pending = changes
	if got := deletionUpdates(d, nodes[:1], req); len(got) != 0 {
		t.Fatal("unchanged observation would write the Secret", got)
	}
}
