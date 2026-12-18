//go:build trafficbundle && accessenvtest

package meshtest

import (
	"bytes"
	"context"
	"encoding/json"
	stdnet "net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
)

func BuildController(t *testing.T, dir string) string {
	t.Helper()
	// The CLI and app-service live in separate Go modules.
	binary := filepath.Join(t.TempDir(), "envtest-controller")
	build := exec.CommandContext(t.Context(), "go", "build", "-race", "-o", binary, "./cmd/traffic-policy-controller/testdata/runner.go")
	build.Dir = dir
	output, err := build.CombinedOutput()
	require.NoError(t, err, "%s", output)
	return binary
}

// NetworkPrerequisites supplies the node status absent from envtest.
func NetworkPrerequisites(t *testing.T, ctx context.Context, k kubernetes.Interface) {
	t.Helper()
	ds := k.AppsV1().DaemonSets("kube-system")
	agent, err := ds.Create(ctx, &apps.DaemonSet{ObjectMeta: meta.ObjectMeta{Name: "calico-node"}, Spec: apps.DaemonSetSpec{Selector: &meta.LabelSelector{MatchLabels: map[string]string{"app": "test"}}, Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: map[string]string{"app": "test"}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "mock", Image: "test"}}}}}}, meta.CreateOptions{})
	require.NoError(t, err)
	agent.Status = apps.DaemonSetStatus{ObservedGeneration: agent.Generation, DesiredNumberScheduled: 1, NumberReady: 1}
	_, err = ds.UpdateStatus(ctx, agent, meta.UpdateOptions{})
	require.NoError(t, err)
	dc := k.AppsV1().Deployments("kube-system")
	dns, err := dc.Create(ctx, &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: "coredns"}, Spec: apps.DeploymentSpec{Selector: agent.Spec.Selector, Template: agent.Spec.Template}}, meta.CreateOptions{})
	require.NoError(t, err)
	dns.Status = apps.DeploymentStatus{Replicas: 1, AvailableReplicas: 1, ReadyReplicas: 1}
	_, err = dc.UpdateStatus(ctx, dns, meta.UpdateOptions{})
	require.NoError(t, err)
}

type Controller struct {
	Process           *exec.Cmd
	Probe             func() int
	Client            kubernetes.Interface
	Revision, Account string
}

// StartController runs the real reconciliation loops with the deployed
// ServiceAccount. The caller reports readiness only after observing /readyz.
func StartController(t *testing.T, ctx context.Context, cfg *rest.Config, k kubernetes.Interface, binary string, result <-chan error, previous string) Controller {
	t.Helper()
	require.True(t, strings.HasPrefix(cfg.Host, "https://127.0.0.1:"))
	listener, err := stdnet.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	probe := func() int {
		client := http.Client{Timeout: time.Second}
		resp, err := client.Get("http://" + address + "/readyz")
		if err != nil {
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	deployments := k.AppsV1().Deployments(namespace)
	for {
		select {
		case err := <-result:
			require.NoError(t, err)
			t.Fatal("installer accepted stale status")
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(150 * time.Millisecond):
		}
		d, err := deployments.Get(ctx, executor, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		require.NoError(t, err)
		sa, err := k.CoreV1().ServiceAccounts(namespace).Get(ctx, executor, meta.GetOptions{})
		require.NoError(t, err)
		require.False(t, *sa.AutomountServiceAccountToken)
		cms := k.CoreV1().ConfigMaps(namespace)
		cm, err := cms.Get(ctx, "traffic-policy-status", meta.GetOptions{})
		if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
			continue
		}
		require.NoError(t, err)
		next := cm.Annotations["revision"]
		require.Len(t, d.Spec.Template.Spec.Containers, 1)
		c := d.Spec.Template.Spec.Containers[0]
		env := map[string]string{}
		for _, v := range c.Env {
			env[v.Name] = v.Value
		}
		if next == previous || env["RELEASE_REVISION"] != next {
			continue
		}
		require.NotEmpty(t, next)
		revision := next
		require.Equal(t, cm.Annotations["access.olares.io/network-installation"], env["TRAFFIC_INSTALLATION_UID"])
		require.Equal(t, string(sa.UID), env["EXECUTOR_UID"])
		require.NotNil(t, c.ReadinessProbe)
		require.Equal(t, "/readyz", c.ReadinessProbe.HTTPGet.Path)
		require.Equal(t, int32(8081), c.ReadinessProbe.HTTPGet.Port.IntVal)
		d.Status = apps.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: 1, UpdatedReplicas: 1}
		_, err = deployments.UpdateStatus(ctx, d, meta.UpdateOptions{})
		require.NoError(t, err)
		token, err := k.CoreV1().ServiceAccounts(namespace).CreateToken(ctx, executor, &auth.TokenRequest{Spec: auth.TokenRequestSpec{ExpirationSeconds: ptr.To(int64(600))}}, meta.CreateOptions{})
		require.NoError(t, err)
		tokenConfig := rest.AnonymousClientConfig(cfg)
		tokenConfig.BearerToken = token.Status.Token
		writer, err := kubernetes.NewForConfig(tokenConfig)
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			_, err := writer.NetworkingV1().NetworkPolicies(namespace).Create(ctx, &net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "probe"}}, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
			return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "olares-network-writer")
		}, 10*time.Second, 150*time.Millisecond)
		input, err := json.Marshal(map[string]any{"Host": cfg.Host, "CA": cfg.CAData, "Token": token.Status.Token,
			"Identity": map[string]any{"Installation": cm.Annotations["access.olares.io/network-installation"], "Account": sa.UID, "Revision": revision, "HelmInstaller": env["HELM_INSTALLER"], "JWKS": 8444}})
		require.NoError(t, err)
		process := exec.CommandContext(ctx, binary)
		process.Env = append(os.Environ(), "LOCAL_PROBE_ADDRESS="+address)
		process.Stdin = bytes.NewReader(input)
		process.Stderr = os.Stderr
		require.NoError(t, process.Start())
		t.Cleanup(func() {
			if process.ProcessState == nil {
				_ = process.Process.Signal(syscall.SIGTERM)
				_ = process.Wait()
			}
		})
		return Controller{Process: process, Probe: probe, Client: writer, Revision: revision, Account: string(sa.UID)}
	}
}
