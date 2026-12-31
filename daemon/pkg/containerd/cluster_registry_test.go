package containerd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	cri "k8s.io/cri-api/pkg/apis/runtime/v1"
)

func TestBatchDeletionAcknowledgementsRespectRevision(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: mirrorSecret, Namespace: "os-platform", ResourceVersion: "2"},
		Data: map[string][]byte{
			"mirrors.json": []byte(`{"a":null,"b":null,"active":{}}`),
			"pending.json": []byte(`{"a":["worker"],"b":["worker"]}`),
		},
	})
	changes := map[string][]string{"a": {}, "b": {}, "active": {"worker"}, "absent": {"worker"}}
	for _, rev := range []string{"1", "2", "2"} {
		if err := AcknowledgeDeletions(ctx, client, rev, changes); err != nil {
			t.Fatal(err)
		}
		secret, _, err := readMirrorSet(ctx, client)
		if err != nil {
			t.Fatal(err)
		}
		p, err := readPending(secret)
		if err != nil || len(p) != 2 || (rev == "1") != (len(p["a"]) == 1 && len(p["b"]) == 1) {
			t.Fatal(rev, p, err)
		}
	}
	writes := 0
	for _, action := range client.Actions() {
		if action.GetVerb() == "update" {
			writes++
		}
	}
	if writes != 1 {
		t.Fatalf("got %d writes for one changed snapshot", writes)
	}
}

func initializeRegistries(t *testing.T, client kubernetes.Interface, domain string) {
	t.Helper()
	if err := InitializeClusterRegistries(t.Context(), client, func() (string, error) { return domain, nil }); err != nil {
		t.Fatal(err)
	}
}

func TestClusterMirrorConvergence(t *testing.T) {
	ctx := context.Background()
	prev := certsDDir
	defer func() { certsDDir = prev }()
	nodeA := filepath.Join(t.TempDir(), "certs.d")
	nodeB := filepath.Join(t.TempDir(), "certs.d")
	certsDDir = nodeA
	original := []byte("server = \"https://registry-1.docker.io\"\nca = \"/node-specific/ca.pem\"\n")
	if err := replaceRegistryHostsFile("docker.io", original); err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset()
	initializeRegistries(t, client, "olares.cn")
	set := func(patch string) {
		t.Helper()
		if err := ChangeClusterRegistry(ctx, client, "docker.io", []byte(patch), false); err != nil {
			t.Fatal(err)
		}
	}
	apply := func(dir string) {
		t.Helper()
		certsDDir = dir
		res, err := ReconcileClusterRegistries(ctx, client)
		if err != nil || len(res.Errors) > 0 {
			t.Fatalf("reconcile: %v, %v", err, res.Errors)
		}
	}
	set(`{"endpoint":["https://mirror-a.example","https://mirror-b.example"]}`)
	apply(nodeA)
	set(`{"skip_verify":true}`)
	apply(nodeB)
	apply(nodeA)
	for _, node := range []string{nodeA, nodeB} {
		certsDDir = node
		endpoints, err := readRegistryMirror("docker.io")
		if err != nil || strings.Join(endpoints, ",") != "https://mirror-a.example,https://mirror-b.example" {
			t.Fatalf("unexpected mirror order: %v, %v", endpoints, err)
		}
		tree, err := readRegistryTree("docker.io")
		if err != nil || tree.Get("skip_verify") != true || (tree.Get("ca") != nil) != (node == nodeA) {
			t.Fatalf("wrong merged configuration, %v", err)
		}
	}
	if err := ChangeClusterRegistry(ctx, client, "docker.io", nil, true); err != nil {
		t.Fatal(err)
	}
	apply(nodeB)
	if _, err := os.Stat(registryHostsPath("docker.io")); !os.IsNotExist(err) {
		t.Fatalf("managed file still exists: %v", err)
	}
	apply(nodeA)
	// Even the master with a preexisting file must not restore it.
	for _, node := range []string{nodeA, nodeB} {
		apply(node)
		if _, err := os.Stat(registryHostsPath("docker.io")); !os.IsNotExist(err) {
			t.Fatalf("deleted config returned: %v", err)
		}
	}
	certsDDir = nodeA
	initializeRegistries(t, client, "olares.com")
	views, err := ClusterRegistryConfigs(ctx, client)
	if err != nil || len(views) != 0 {
		t.Fatal("restart recreated default", err)
	}
}

func TestEmptyClusterRegistryPatchPreservesDesiredState(t *testing.T) {
	registryTestDirs(t)
	ctx, client := context.Background(), fake.NewSimpleClientset()
	initializeRegistries(t, client, "example.com")
	const registry = "up.example"
	checkEmpty := func() {
		t.Helper()
		client.ClearActions()
		if err := ChangeClusterRegistry(ctx, client, registry, []byte(`{}`), false); err != nil {
			t.Fatal(err)
		}
		for _, action := range client.Actions() {
			if action.GetVerb() != "get" {
				t.Fatalf("empty patch modified desired state: %s", action.GetVerb())
			}
		}
	}
	checkEmpty()
	if err := ChangeClusterRegistry(ctx, client, registry, []byte(`{"endpoint":["https://mirror.example"]}`), false); err != nil {
		t.Fatal(err)
	}
	checkEmpty()
	for _, invalid := range []string{"", "null", "[]", "1"} {
		if err := ChangeClusterRegistry(ctx, client, registry, []byte(invalid), false); err == nil {
			t.Fatalf("accepted invalid patch %q", invalid)
		}
	}
}

func TestClusterSettingsOverrideNodeDrift(t *testing.T) {
	registryTestDirs(t)
	ctx, client := t.Context(), fake.NewSimpleClientset()
	initializeRegistries(t, client, "example.com")
	const name = "docker.io"
	manual := []byte("server = \"https://new.example\"\n[header]\nAuthorization = [\"Basic dTpw\"]\n")
	if err := replaceRegistryHostsFile(name, manual); err != nil {
		t.Fatal(err)
	}
	if state, err := CheckMirrors(ctx, client, name, false); err != nil || state.Errors[name] != "pending" {
		t.Fatal(state, err)
	}
	for range 2 {
		if state, err := ReconcileClusterRegistries(ctx, client); err != nil || len(state.Errors) != 0 {
			t.Fatal(err, state)
		}
		cfg, err := readRegistryConfig(name)
		if err != nil || cfg.Server != canonicalServer(name) || cfg.HasAuth || strings.Join(cfg.Endpoints, ",") != "https://mirrors.olares.com" {
			t.Fatal(cfg, err)
		}
	}
}

func TestClusterConfigMasksStoredPassword(t *testing.T) {
	registryTestDirs(t)
	ctx := context.Background()
	c := fake.NewSimpleClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "os-platform", Name: mirrorSecret}, Data: map[string][]byte{"mirrors.json": []byte(`{"up.example":{"auth":{"username":"alice","password":"test-only-value"}}}`)}})
	views, err := ClusterRegistryConfigs(ctx, c)
	if err != nil || views["up.example"] == nil || !views["up.example"].HasAuth {
		t.Fatalf("expected configured credential: %v", err)
	}
	raw, err := json.Marshal(views)
	if err != nil || strings.Contains(string(raw), "test-only-value") || strings.Contains(string(raw), "alice") {
		t.Fatal("configuration view includes a credential")
	}
}

func TestImportedRegistryURLsAreMaskedWithoutRewritingTheFile(t *testing.T) {
	registryTestDirs(t)
	endpoint := "https://qa:temporary-value@mirror.example/cache?token=temporary-value"
	src := []byte("server = \"https://up.example\"\n[host.\"" + endpoint + "\"]\ncapabilities = ['pull']\n")
	if err := replaceRegistryHostsFile("up.example", src); err != nil {
		t.Fatal(err)
	}
	config, err := readRegistryConfig("up.example")
	if err != nil || strings.Join(config.Endpoints, ",") != "https://mirror.example/cache" {
		t.Fatal("imported endpoint address did not redact credentials")
	}
	if _, err := normalizeEndpoint(endpoint); err == nil || strings.Contains(err.Error(), "temporary-value") {
		t.Fatal("new credential-bearing URL was accepted or disclosed")
	}
	original, err := os.ReadFile(registryHostsPath("up.example"))
	if err != nil || string(original) != string(src) {
		t.Fatal("reading the endpoint changed the original file")
	}
}

func TestImageProtectionAndPodReferences(t *testing.T) {
	s := nodeImageServices{}
	used := imageUsage([]*cri.Container{{
		Id: "container", State: cri.ContainerState_CONTAINER_RUNNING,
		ImageId: "sha256:abc", ImageRef: "registry.example/u/repo@sha256:def",
		Labels: map[string]string{"io.kubernetes.pod.namespace": "ns", "io.kubernetes.pod.name": "pod"},
	}})
	img := s.nodeImage(&cri.Image{Id: "sha256:abc", RepoTags: []string{"example/pause:3.10"}, RepoDigests: []string{"registry.example/u/repo@sha256:def"}}, used)
	if !img.Protected || strings.Join(img.Pods, ",") != "ns/pod" {
		t.Fatalf("unexpected protection or pod references: %v", img)
	}
	if s.nodeImage(&cri.Image{RepoTags: []string{"example/unpause-worker:1"}}, nil).Protected {
		t.Fatal("matched a non-sandbox image")
	}
	if !s.nodeImage(&cri.Image{Pinned: true}, nil).Protected {
		t.Fatal("ignored CRI image pin")
	}
}

func TestRegistryGroupingUsesDistributionNames(t *testing.T) {
	img := &cri.Image{RepoTags: []string{"alpine:3", "team/app:v1", "localhost:5000/team/app:v1", "localhost:5000/team/app:current"}}
	if got := strings.Join(imageRegistries(img), ","); got != "docker.io,localhost:5000" {
		t.Fatalf("unexpected registries %v", got)
	}
}

func TestClusterMirrorPatchJoinAndTargetedRetry(t *testing.T) {
	registryTestDirs(t)
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	const source = "registry.example:5000"
	const other = "other.example"
	master := certsDDir
	if err := replaceRegistryHostsFile(source, []byte(`server="https://registry.example:5000"
[header]
Authorization=["Basic dTpw"]
[host."https://mirror.example"]
capabilities=["pull","resolve"]
`)); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := ChangeClusterRegistry(ctx, client, name, []byte(body), false); err != nil {
			t.Fatal(err)
		}
	}
	initializeRegistries(t, client, "example.com")
	write(source, `{"skip_verify":true}`)
	write(other, `{"server":"https://other.example"}`)
	if state, err := ReconcileClusterRegistries(ctx, client); err != nil || len(state.Errors) > 0 {
		t.Fatal(state, err)
	}
	certsDDir = filepath.Join(t.TempDir(), "worker")
	state, err := CheckMirrors(ctx, client, "", false)
	if err != nil || len(state.Errors) != 3 || state.Errors[source] != "pending" {
		t.Fatal(state, err)
	}
	if _, err = os.Stat(certsDDir); !os.IsNotExist(err) {
		t.Fatal("read-only status created a directory")
	}
	state, err = CheckMirrors(ctx, client, source, true)
	if err != nil || len(state.Errors) != 0 {
		t.Fatal(state, err)
	}
	if _, err = os.Stat(registryHostsPath(other)); !os.IsNotExist(err) {
		t.Fatal("retry touched another source")
	}
	cfg, err := readRegistryConfig(source)
	if err != nil || !cfg.HasAuth || !cfg.SkipVerify || strings.Join(cfg.Endpoints, ",") != "https://mirror.example" {
		t.Fatal(cfg, err)
	}
	worker := certsDDir
	certsDDir = master
	write(source, `{"auth":{"username":"alice","password":"rotated"}}`)
	certsDDir = worker
	state, err = CheckMirrors(ctx, client, source, false)
	if err != nil || state.Errors[source] != "pending" {
		t.Fatal("failed to detect different credentials with identical has_auth", state, err)
	}
	payload, _ := json.Marshal(state)
	if strings.Contains(string(payload), "rotated") || strings.Contains(string(payload), "Basic") {
		t.Fatal("status included a credential")
	}
	for _, node := range []string{master, worker, filepath.Join(t.TempDir(), "join")} {
		certsDDir = node
		if state, err := ReconcileClusterRegistries(ctx, client); err != nil || len(state.Errors) != 0 {
			t.Fatal(state, err)
		}
		if state, err := CheckMirrors(ctx, client, "", false); err != nil || len(state.Errors) != 0 {
			t.Fatal(state, err)
		}
		cfg, err := readRegistryConfig(source)
		if err != nil || !cfg.HasAuth {
			t.Fatal("lost auth", err)
		}
	}
}

func TestClusterMirrorRejectsSystemSource(t *testing.T) {
	registryTestDirs(t)
	const name = "registry.tenant.example"
	original := []byte(zotHostsMarker + "server = \"http://10.0.0.1:5000\"\n")
	if err := replaceRegistryHostsFile(name, original); err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset()
	for _, remove := range []bool{true, false} {
		if err := ChangeClusterRegistry(context.Background(), client, name, []byte(`{"endpoint":[]}`), remove); err == nil {
			t.Fatal("accepted managed alias")
		}
	}
	if err := KnownRegistry(context.Background(), name); err == nil {
		t.Fatal("allowed credential probe for managed alias")
	}
	if cfg, err := readRegistryConfig(name); err != nil || !cfg.ReadOnly {
		t.Fatal(cfg, err)
	}
	if got, err := os.ReadFile(registryHostsPath(name)); err != nil || string(got) != string(original) {
		t.Fatal("modified system-managed file")
	}
}
