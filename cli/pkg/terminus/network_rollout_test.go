//go:build trafficbundle && accessenvtest

package terminus

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/cache"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"

	"github.com/beclab/Olares/cli/pkg/release/app"
	policy "github.com/beclab/Olares/cli/pkg/trafficpolicy"
	"github.com/beclab/Olares/cli/pkg/utils"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	cfgapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

type wizardRuntime struct {
	connector.Runtime
	dir  string
	host *wizardHost
}

type wizardHost struct {
	connector.Host
	command string
}

func (h *wizardHost) SudoPrefixIfNecessary(s string) string { return s }
func (h *wizardHost) CmdExtWithContext(_ context.Context, cmd string, _ bool, _ bool) (string, error) {
	h.command = cmd
	return "", fmt.Errorf("unexpected runtime image lookup")
}

type wizardOS struct{ connector.Systems }

func (wizardOS) IsDarwin() bool                          { return true }
func (r wizardRuntime) GetSystemInfo() connector.Systems { return wizardOS{} }
func (r wizardRuntime) GetInstallerDir() string          { return r.dir }
func (r wizardRuntime) GetRunner() *connector.Runner     { return &connector.Runner{Host: r.host} }

// Helm and the production policy writer run against an isolated API server.
// Only node inventory and workload availability are simulated. The test
// starts the writer with a short-lived token for the chart's ServiceAccount.
func TestTrafficPolicyHelmInstallAndUpgrade(t *testing.T) {
	fresh := runTrafficInstall(t, false)
	upgrade := runTrafficInstall(t, true)
	require.Equal(t, fresh, upgrade, "fresh and upgrade must converge to the same policies")
}
func runTrafficInstall(t *testing.T, seed bool) []map[string]net.NetworkPolicySpec {
	var snapshots []map[string]net.NetworkPolicySpec
	// The CLI and app-service live in separate Go modules.
	binary := filepath.Join(t.TempDir(), "envtest-controller")
	build := exec.CommandContext(t.Context(), "go", "build", "-race", "-o", binary, "./cmd/traffic-policy-controller/testdata/runner.go")
	build.Dir = "../../../framework/app-service"
	output, err := build.CombinedOutput()
	require.NoError(t, err, "%s", output)
	env := &envtest.Environment{UseExistingCluster: ptr.To(false)}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	root := t.TempDir()
	path := filepath.Join(root, "kubeconfig")
	data := cfgapi.Config{CurrentContext: "test", Contexts: map[string]*cfgapi.Context{"test": {Cluster: "test", AuthInfo: "admin"}}, Clusters: map[string]*cfgapi.Cluster{"test": {Server: cfg.Host, CertificateAuthorityData: cfg.CAData}}, AuthInfos: map[string]*cfgapi.AuthInfo{"admin": {ClientCertificateData: cfg.CertData, ClientKeyData: cfg.KeyData}}}
	require.NoError(t, clientcmd.WriteToFile(data, path))
	t.Setenv("KUBECONFIG", path)
	t.Setenv("HELM_DRIVER", "secret")
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("HELM_KUBEAPISERVER", cfg.Host)
	t.Setenv("HELM_KUBECONTEXT", "test")
	t.Setenv("HELM_CACHE_HOME", filepath.Join(root, "cache"))
	check, err := ctrl.GetConfig()
	require.NoError(t, err)
	require.Equal(t, cfg.Host, check.Host)
	k, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 148*time.Second)
	defer cancel()
	wizard := wizardRuntime{dir: root, host: &wizardHost{}}
	mod := &InstallTrafficPolicyModule{}
	mod.Init()
	require.Len(t, mod.Tasks, 1)
	action := mod.Tasks[0].(*task.LocalTask).Action.(*InstallTrafficPolicy)
	action.PipelineCache = cache.NewCache()
	action.KubeConf = &common.KubeConf{Arg: &common.Argument{MinikubeProfile: "olares"}}
	require.NoFileExists(t, filepath.Join(wizard.dir, "wizard/config/traffic-policy-controller/components.json"))
	const control = policy.Namespace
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
	dir := filepath.Join(root, "wizard/config")
	func() {
		origin, e := os.Getwd()
		require.NoError(t, e)
		require.NoError(t, os.Chdir("../../.."))
		defer os.Chdir(origin)
		require.NoError(t, app.NewManager(".", root).Package())
	}()
	if seed {
		wizard.dir = filepath.Join(t.TempDir(), "dist")
		packageWizard := exec.CommandContext(ctx, "bash", "build/package.sh")
		packageWizard.Dir = "../../.."
		packageWizard.Env = append(os.Environ(), "DIST_PATH="+wizard.dir)
		log, e := packageWizard.CombinedOutput()
		require.NoError(t, e, "%s", log)
	}
	var delayed *core.Namespace

	const crds = "../../../framework/app-service/.olares/config/cluster/crds/"
	installed, err := envtest.InstallCRDs(cfg, envtest.CRDInstallOptions{Paths: []string{
		crds + "appaccesspolicies.access.olares.io.yaml", crds + "appaccessrequests.access.olares.io.yaml", crds + "appcapabilitysets.access.olares.io.yaml",
		crds + "app.bytetrade.io_applicationmanagers.yaml", crds + "app.bytetrade.io_applications.yaml", crds + "gateway.olares.io_sharedrouteregistries.yaml",
	}, ErrorIfPathMissing: true})
	require.NoError(t, err)
	require.Len(t, installed, 6)
	for _, template := range []string{"system_namespace", "user-system-ns", "user-namespace"} {
		content, err := os.ReadFile("../../../build/base-package/wizard/config/settings/templates/" + template + ".yaml")
		require.NoError(t, err)
		raw := strings.NewReplacer("{{ .Values.user.name }}", "first", "{{ .Values.namespace.name }}", "user-space-first").Replace(string(content))
		dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(raw), 4096)
		for {
			var item core.Namespace
			err := dec.Decode(&item)
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			if item.Name == "" {
				continue
			}
			item.Annotations["meta.helm.sh/release-name"] = "settings"
			item.Annotations["meta.helm.sh/release-namespace"] = "default"
			if item.Name == "os-protected" {
				delayed = item.DeepCopy()
				continue
			}
			_, err = k.CoreV1().Namespaces().Create(ctx, &item, meta.CreateOptions{})
			require.NoError(t, err)
		}
	}
	reuse := false
	var stableZot string
	business := func(version string, legacy bool) {
		for _, ns := range []string{"os-platform", "os-framework"} {
			h, s, err := utils.InitConfig(cfg, ns)
			require.NoError(t, err)
			require.NoError(t, utils.UpgradeCharts(ctx, h, s, ns, filepath.Join("testdata/network", version, ns), "", ns, map[string]interface{}{"legacyGateway": legacy}, reuse))
		}
		reuse = true
	}
	require.DirExists(t, dir)

	if seed {
		business("old", true)
		old, err := k.NetworkingV1().NetworkPolicies("").List(ctx, meta.ListOptions{})
		require.NoError(t, err)
		require.Len(t, old.Items, 7)
		for _, v := range old.Items {
			if v.Name == "app-gateway-mesh-np" {
				v.Labels["app.kubernetes.io/managed-by"] = "app-service"
				if v.Namespace == "os-gateway" {
					v.Annotations = nil
				}
				_, err = k.NetworkingV1().NetworkPolicies(v.Namespace).Update(ctx, &v, meta.UpdateOptions{})
				require.NoError(t, err)
			}
		}
		t.Log("seeded old 1.12.9 Helm and hook policies with app-service ownership on both gateway objects")

	}
	var headscaleUID, writerUID, revision string
	for attempt := 1; attempt <= 4; attempt++ {
		var process *exec.Cmd
		var writeClient kubernetes.Interface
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
		lateName := "user-space-late1"
		var late *core.Namespace
		if attempt == 1 {
			late, err = k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: lateName}}, meta.CreateOptions{})
		} else {
			late, err = k.CoreV1().Namespaces().Get(ctx, lateName, meta.GetOptions{})
			require.NoError(t, err)
			delete(late.Labels, "bytetrade.io/ns-owner")
			late, err = k.CoreV1().Namespaces().Update(ctx, late, meta.UpdateOptions{})
		}
		require.NoError(t, err)
		if attempt > 1 {
			action = &InstallTrafficPolicy{}
			action.KubeConf = &common.KubeConf{Arg: &common.Argument{MinikubeProfile: "olares"}}
			action.PipelineCache = cache.NewCache()
			require.ErrorContains(t, action.Execute(wizardRuntime{dir: t.TempDir(), host: wizard.host}), "load traffic policy chart")

		}
		result := make(chan error, 1)
		go func() { result <- action.Execute(wizard) }()
		deployments := k.AppsV1().Deployments(control)
		for {
			select {
			case err := <-result:
				require.NoError(t, err)
				t.Fatal("installer accepted stale status")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(150 * time.Millisecond):
			}
			d, err := deployments.Get(ctx, policy.Name, meta.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			require.NoError(t, err)
			sa, err := k.CoreV1().ServiceAccounts(control).Get(ctx, policy.Name, meta.GetOptions{})
			require.NoError(t, err)
			require.False(t, *sa.AutomountServiceAccountToken)
			if writerUID == "" {
				writerUID = string(sa.UID)
			} else {
				require.Equal(t, writerUID, string(sa.UID))
			}
			cms := k.CoreV1().ConfigMaps(control)
			cm, err := cms.Get(ctx, "traffic-policy-status", meta.GetOptions{})
			if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
				continue
			}
			require.NoError(t, err)
			next := cm.Annotations["revision"]
			if next == revision || d.Spec.Template.Spec.Containers[0].Env[2].Value != next {
				continue
			}
			require.NotEmpty(t, next)
			revision = next
			c := d.Spec.Template.Spec.Containers[0]
			require.NotNil(t, c.ReadinessProbe)
			require.Equal(t, "/readyz", c.ReadinessProbe.HTTPGet.Path)
			require.Equal(t, int32(8081), c.ReadinessProbe.HTTPGet.Port.IntVal)
			d.Status = apps.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: 1, UpdatedReplicas: 1}
			_, err = deployments.UpdateStatus(ctx, d, meta.UpdateOptions{})
			require.NoError(t, err)
			token, err := k.CoreV1().ServiceAccounts(control).CreateToken(ctx, policy.Name, &auth.TokenRequest{Spec: auth.TokenRequestSpec{ExpirationSeconds: ptr.To(int64(600))}}, meta.CreateOptions{})
			require.NoError(t, err)
			tokenConfig := rest.AnonymousClientConfig(cfg)
			tokenConfig.BearerToken = token.Status.Token
			writer, err := kubernetes.NewForConfig(tokenConfig)
			require.NoError(t, err)
			require.Eventually(t, func() bool {
				_, err := writer.NetworkingV1().NetworkPolicies(control).Create(ctx, &net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "probe"}}, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
				return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "olares-network-writer")
			}, 10*time.Second, 150*time.Millisecond)
			input, err := json.Marshal(map[string]any{"Host": cfg.Host, "CA": cfg.CAData, "Token": token.Status.Token,
				"Identity": map[string]any{"Installation": cm.Annotations["access.olares.io/network-installation"], "Account": sa.UID, "Revision": revision, "HelmInstaller": d.Spec.Template.Spec.Containers[0].Env[3].Value, "JWKS": 8444}})
			require.NoError(t, err)
			process = exec.CommandContext(ctx, binary)
			writeClient = writer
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
			break
		}
		// A missing required system namespace must gate readiness and the CLI.
		if attempt == 1 {
			require.Eventually(t, func() bool {
				cm, err := k.CoreV1().ConfigMaps(control).Get(ctx, "traffic-policy-status", meta.GetOptions{})
				return err == nil && cm.Data["policies.os-platform"] != "" && probe() == 503
			}, 25*time.Second, 100*time.Millisecond)
			select {
			case err := <-result:
				t.Fatalf("premature readiness: %v", err)
			case <-time.After(2100 * time.Millisecond):
			}
			require.Equal(t, 503, probe())
			_, err = k.CoreV1().Namespaces().Create(ctx, delayed, meta.CreateOptions{})
			require.NoError(t, err)
			t.Log("503 with absent os-protected, CLI stayed blocked")
		}
		require.Eventually(t, func() bool { return probe() == 200 }, 25*time.Second, 100*time.Millisecond)
		require.Eventually(t, func() bool {
			cm, err := k.CoreV1().ConfigMaps(control).Get(ctx, "traffic-policy-status", meta.GetOptions{})
			return err == nil && cm.Data["revision"] == revision && cm.Data["policies.os-framework"] != "" && cm.Data["ns."+lateName] == "blocked"
		}, 15*time.Second, 100*time.Millisecond)
		isolated, err := k.NetworkingV1().NetworkPolicies(lateName).List(ctx, meta.ListOptions{})
		require.NoError(t, err)
		require.Len(t, isolated.Items, 1)
		require.Empty(t, isolated.Items[0].Spec.Ingress)
		require.Equal(t, "baseline", isolated.Items[0].Labels["access.olares.io/network-class"])
		require.Equal(t, "none", isolated.Items[0].Labels["access.olares.io/http-compat"])
		all, err := k.NetworkingV1().NetworkPolicies("").List(ctx, meta.ListOptions{})
		require.NoError(t, err)
		for _, np := range all.Items {
			require.Equal(t, policy.Name, np.Labels["app.kubernetes.io/managed-by"])
			require.NotContains(t, np.Name, "app-gateway-mesh-np")
		}
		for _, name := range []string{"os-platform", "os-framework", "os-protected", "os-mesh", "os-network", "os-gateway", "kube-system"} {
			policies, err := k.NetworkingV1().NetworkPolicies(name).List(ctx, meta.ListOptions{})
			require.NoError(t, err)
			require.NotEmpty(t, policies.Items)
		}
		// Separate control-plane and webhook grants and one deny-only protected baseline.
		// Late user-space enrollment replaces one isolated policy with two.
		const nativePolicies = 32
		if attempt == 1 {
			for _, ns := range []string{"os-mesh", "os-gateway"} {
				old := &net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "app-gateway-mesh-np", Namespace: ns, Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework"}}}
				old.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
				old.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{{NamespaceSelector: &meta.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "os-gateway"}}}}}}
				_, err := k.NetworkingV1().NetworkPolicies(ns).Create(ctx, old, meta.CreateOptions{})
				require.True(t, apierrors.IsForbidden(err), "%s: %v", ns, err)
				require.ErrorContains(t, err, "olares-network-writer")
			}
			rules := k.NetworkingV1().NetworkPolicies("os-platform")
			if !seed {
				require.Len(t, all.Items, nativePolicies-1)
				for _, np := range all.Items {
					require.False(t, strings.HasPrefix(np.Name, "olares-"))
				}
				t.Log("fresh: 31 baseline and runtime policies before Helm, no component grant")
			} else {
				require.Len(t, all.Items, nativePolicies-1+5)
			}
			wanted, err := rules.Get(ctx, "os-system-np", meta.GetOptions{})
			require.NoError(t, err)
			require.True(t, apierrors.IsForbidden(rules.Delete(ctx, wanted.Name, meta.DeleteOptions{})))
			require.NoError(t, writeClient.NetworkingV1().NetworkPolicies("os-platform").Delete(ctx, wanted.Name, meta.DeleteOptions{}))
			require.Eventually(t, func() bool { return probe() == 503 }, 10*time.Second, 20*time.Millisecond)
			require.Eventually(t, func() bool { return probe() == 200 }, 15*time.Second, 100*time.Millisecond)
			fixed, err := rules.Get(ctx, wanted.Name, meta.GetOptions{})
			require.NoError(t, err)
			require.NotEqual(t, wanted.UID, fixed.UID)
			require.Equal(t, wanted.Spec, fixed.Spec)
			t.Log("200 -> 503 -> 200 with actual deletion, repair and readback")
		}
		select {
		case err := <-result:
			t.Fatalf("CLI advanced without Deployment Ready: %v", err)
		default:
		}
		// envtest has no kubelet. Propagate the probe outcome to this exact rollout.
		d, err := deployments.Get(ctx, policy.Name, meta.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, 200, probe())
		d.Status = apps.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1, ReadyReplicas: 1}
		_, err = deployments.UpdateStatus(ctx, d, meta.UpdateOptions{})
		require.NoError(t, err)
		select {
		case err := <-result:
			require.NoError(t, err)
		case <-time.After(7 * time.Second):
			t.Fatal("isolated tenant prevented deployment")
		}
		t.Log("unverified tenant isolated without blocking rollout")
		late.Labels["bytetrade.io/ns-owner"] = strings.TrimPrefix(lateName, "user-space-")
		_, err = k.CoreV1().Namespaces().Update(ctx, late, meta.UpdateOptions{})
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			cm, err := k.CoreV1().ConfigMaps(control).Get(ctx, "traffic-policy-status", meta.GetOptions{})
			return err == nil && cm.Data["ns."+lateName] == string(late.UID)
		}, 15*time.Second, 100*time.Millisecond)
		version := "old"
		wantCount := nativePolicies + 5
		wantPort := int32(0)
		if attempt == 2 {
			version = "added"
			wantCount++
			wantPort = 8855
		}
		if attempt == 3 {
			version = "changed"
			wantCount++
			wantPort = 8856
		}
		if attempt == 4 {
			_, err := k.NetworkingV1().NetworkPolicies("os-platform").Get(ctx, "olares-fixture", meta.GetOptions{})
			require.NoError(t, err)
			t.Log("prior component survives an incomplete release")
		}
		business(version, false)
		require.NoError(t, RequireTrafficRollout(action.PipelineCache))
		accessNS, err := k.CoreV1().Namespaces().Get(ctx, policy.Namespace, meta.GetOptions{})
		require.NoError(t, err)
		status, err := k.CoreV1().ConfigMaps(control).Get(ctx, "traffic-policy-status", meta.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, string(accessNS.UID), status.Annotations["access.olares.io/network-installation"])
		require.NoError(t, CompleteSystemCharts(ctx, cfg, action.PipelineCache))
		require.Eventually(t, func() bool {
			all, err := k.NetworkingV1().NetworkPolicies("").List(ctx, meta.ListOptions{})
			if err != nil || len(all.Items) != wantCount || probe() != 200 {
				return false
			}
			n := 0
			for _, np := range all.Items {
				if np.Labels["app.kubernetes.io/managed-by"] != policy.Name {
					return false
				}
				if strings.HasPrefix(np.Name, "olares-") {
					n++
				}
			}
			if wantPort > 0 {
				p, err := k.NetworkingV1().NetworkPolicies("os-platform").Get(ctx, "olares-fixture", meta.GetOptions{})
				if err != nil || p.Spec.Ingress[0].Ports[0].Port.IntVal != wantPort {
					return false
				}
			}
			return n == wantCount-nativePolicies
		}, 20*time.Second, 100*time.Millisecond)
		t.Logf("observed %d Helm policies, expected component port %d", wantCount-nativePolicies, wantPort)
		for name, receiver := range map[string]string{"integration-mesh-inbound": "integration-api", "infisical-mesh-inbound": "infisical"} {
			p, e := k.NetworkingV1().NetworkPolicies("os-protected").Get(ctx, name, meta.GetOptions{})
			require.NoError(t, e)
			require.Equal(t, map[string]string{"app": receiver, "linkerd.io/control-plane-ns": "os-mesh"}, p.Spec.PodSelector.MatchLabels)
			require.Len(t, p.Spec.Ingress, 1)
			rule := p.Spec.Ingress[0]
			require.Len(t, rule.Ports, 1)
			require.Equal(t, int32(4143), rule.Ports[0].Port.IntVal)
			require.Equal(t, core.ProtocolTCP, *rule.Ports[0].Protocol)
			require.Len(t, rule.From, 3)
			for _, peer := range rule.From {
				require.NotNil(t, peer.NamespaceSelector)
				require.NotEmpty(t, peer.NamespaceSelector.MatchLabels)
				require.Equal(t, "os-mesh", peer.PodSelector.MatchLabels["linkerd.io/control-plane-ns"])
				require.Len(t, peer.PodSelector.MatchLabels, 2)
			}
			if receiver == "integration-api" {
				require.Equal(t, map[string]string{"bytetrade.io/ns-type": "user-space"}, rule.From[0].NamespaceSelector.MatchLabels)
				require.Equal(t, "bfl", rule.From[0].PodSelector.MatchLabels["tier"])
				for _, source := range rule.From[1:] {
					require.Equal(t, map[string]string{"kubernetes.io/metadata.name": "os-framework"}, source.NamespaceSelector.MatchLabels)
				}
				require.Equal(t, "files", rule.From[1].PodSelector.MatchLabels["app"])
				require.Equal(t, "backup", rule.From[2].PodSelector.MatchLabels["tier"])
			} else {
				require.Equal(t, "integration-api", rule.From[0].PodSelector.MatchLabels["app"])
				require.Equal(t, "olares-app", rule.From[1].PodSelector.MatchLabels["app"])
				require.Equal(t, map[string]string{"kubernetes.io/metadata.name": "os-framework"}, rule.From[2].NamespaceSelector.MatchLabels)
				require.Equal(t, "tapr-sysevent", rule.From[2].PodSelector.MatchLabels["app"])
			}
		}
		z, err := k.NetworkingV1().NetworkPolicies("os-platform").Get(ctx, "olares-zot-from-l4-gateway", meta.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, map[string]string{"app": "zot"}, z.Spec.PodSelector.MatchLabels)
		require.Len(t, z.Spec.Ingress, 1)
		ingress := z.Spec.Ingress[0]
		require.Len(t, ingress.From, 1)
		require.NotNil(t, ingress.From[0].PodSelector)
		require.NotNil(t, ingress.From[0].NamespaceSelector)
		require.Equal(t, map[string]string{"app": "l4-bfl-proxy"}, ingress.From[0].PodSelector.MatchLabels)
		require.Equal(t, map[string]string{"kubernetes.io/metadata.name": "os-network"}, ingress.From[0].NamespaceSelector.MatchLabels)
		require.Len(t, ingress.Ports, 2)
		var ports []int32
		for _, p := range ingress.Ports {
			require.NotNil(t, p.Port)
			require.Equal(t, core.ProtocolTCP, *p.Protocol)
			ports = append(ports, p.Port.IntVal)
		}
		require.ElementsMatch(t, []int32{5000, 8080}, ports)
		if attempt == 1 {
			stableZot = string(z.UID)
		}
		require.Equal(t, stableZot, string(z.UID))
		rcpt, err := k.CoreV1().ConfigMaps(control).Get(ctx, "traffic-policy-status", meta.GetOptions{})
		require.NoError(t, err)
		require.NotEmpty(t, rcpt.Data["helm.sha256"])
		require.Equal(t, rcpt.Annotations["revision"], rcpt.Annotations["access.olares.io/helm-complete"])
		rcpt.Data["helm.json"] = "{}"
		_, err = k.CoreV1().ConfigMaps(control).Update(ctx, rcpt, meta.UpdateOptions{DryRun: []string{meta.DryRunAll}})
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		require.ErrorContains(t, err, "Only the network executor may publish a network receipt")
		require.ErrorContains(t, err, "olares-network-receipt")
		verifyMeshAdmission(t, k)
		verifyIntegrationProvider(t, k, wizard.dir)
		if attempt == 1 {
			rules := writeClient.NetworkingV1().NetworkPolicies("os-platform")
			zot, err := rules.Get(ctx, "olares-zot-from-l4-gateway", meta.GetOptions{})
			require.NoError(t, err)
			saved := zot.DeepCopy()
			// A metadata or spec repair may require a complete inventory read.
			// Assert that it does not rewrite any unrelated stored policy.
			otherVersions := func() map[string]string {
				t.Helper()
				list, err := k.NetworkingV1().NetworkPolicies("").List(ctx, meta.ListOptions{})
				require.NoError(t, err)
				versions := make(map[string]string)
				for _, np := range list.Items {
					if np.Namespace == saved.Namespace && np.Name == saved.Name {
						continue
					}
					require.NotEmpty(t, np.ResourceVersion)
					versions[np.Namespace+"/"+np.Name] = np.ResourceVersion
				}
				return versions
			}
			before := otherVersions()
			require.Len(t, before, wantCount-1)
			raw := &net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "zot-from-l4-gateway", Namespace: "os-platform", Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": "os-platform", "meta.helm.sh/release-namespace": "os-platform"}}, Spec: *saved.Spec.DeepCopy()}
			other := rest.CopyConfig(cfg)
			other.Impersonate = rest.ImpersonationConfig{UserName: "test-other-actor", Groups: []string{"system:masters"}}
			outsider, err := kubernetes.NewForConfig(other)
			require.NoError(t, err)
			_, err = outsider.NetworkingV1().NetworkPolicies("os-platform").Create(ctx, raw, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
			require.True(t, apierrors.IsForbidden(err))
			require.ErrorContains(t, err, "olares-network-writer")
			for _, mutate := range []func(*net.NetworkPolicy){
				func(p *net.NetworkPolicy) { p.Spec.Ingress[0].From[0].NamespaceSelector = &meta.LabelSelector{} },
				func(p *net.NetworkPolicy) { p.Annotations["meta.helm.sh/release-name"] = "wrong" },
				func(p *net.NetworkPolicy) { p.Spec.Ingress = []net.NetworkPolicyIngressRule{{}} },
				func(p *net.NetworkPolicy) { p.Spec.PolicyTypes = append(p.Spec.PolicyTypes, net.PolicyTypeEgress) },
			} {
				bad := raw.DeepCopy()
				mutate(bad)
				_, err = k.NetworkingV1().NetworkPolicies("os-platform").Create(ctx, bad, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
				require.True(t, apierrors.IsForbidden(err))
				require.ErrorContains(t, err, "olares-network-writer")
			}
			t.Log("verified non-installer, wildcard, foreign release and mixed egress denied")
			require.Equal(t, "http-compat", saved.Labels["access.olares.io/network-class"])
			zot.Labels["access.olares.io/network-class"] = "baseline"
			delete(zot.Labels, "access.olares.io/http-compat")
			_, err = rules.Update(ctx, zot, meta.UpdateOptions{})
			require.NoError(t, err)
			require.Eventually(t, func() bool {
				got, e := rules.Get(ctx, zot.Name, meta.GetOptions{})
				return e == nil && got.Labels["access.olares.io/network-class"] == "http-compat" && got.Labels["access.olares.io/http-compat"] == "direct"
			}, 15*time.Second, 100*time.Millisecond)
			zot, err = rules.Get(ctx, zot.Name, meta.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, saved.UID, zot.UID)
			require.Equal(t, saved.Spec, zot.Spec)
			require.NotEqual(t, saved.ResourceVersion, zot.ResourceVersion)
			require.Equal(t, before, otherVersions())
			t.Log("repaired label-only drift in place")

			zot.Spec.Ingress = nil
			_, err = rules.Update(ctx, zot, meta.UpdateOptions{})
			require.NoError(t, err)
			require.Eventually(t, func() bool {
				got, err := rules.Get(ctx, zot.Name, meta.GetOptions{})
				return err == nil && len(got.Spec.Ingress) > 0
			}, 15*time.Second, 100*time.Millisecond)
			fixed, err := rules.Get(ctx, zot.Name, meta.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, saved.UID, fixed.UID)
			require.Equal(t, saved.Spec, fixed.Spec)
			require.NotEqual(t, zot.ResourceVersion, fixed.ResourceVersion)
			require.Equal(t, before, otherVersions())
			extra := saved.DeepCopy()
			extra.Name = "temporary-drift"
			extra.UID = ""
			extra.ResourceVersion = ""
			_, err = rules.Create(ctx, extra, meta.CreateOptions{})
			require.NoError(t, err)
			require.Eventually(t, func() bool {
				_, err := rules.Get(ctx, extra.Name, meta.GetOptions{})
				return apierrors.IsNotFound(err) && probe() == 200
			}, 15*time.Second, 100*time.Millisecond)
			require.Equal(t, before, otherVersions())
			t.Logf("repaired drift and pruned an extra policy after CLI exit without changing %d unrelated resource versions", len(before))
		}
		if attempt == 2 {
			rules := k.NetworkingV1().NetworkPolicies("os-platform")
			approved, err := rules.Get(ctx, "olares-zot-from-l4-gateway", meta.GetOptions{})
			require.NoError(t, err)
			require.NoError(t, writeClient.NetworkingV1().NetworkPolicies("os-platform").Delete(ctx, approved.Name, meta.DeleteOptions{}))
			require.Eventually(t, func() bool {
				repaired, err := rules.Get(ctx, approved.Name, meta.GetOptions{})
				return err == nil && repaired.UID != approved.UID && len(repaired.Spec.Ingress) == 1 && probe() == 200
			}, 20*time.Second, 100*time.Millisecond)
			restored, err := rules.Get(ctx, approved.Name, meta.GetOptions{})
			require.NoError(t, err)
			require.NotEqual(t, stableZot, string(restored.UID))
			require.Equal(t, approved.Spec, restored.Spec)
			stableZot = string(restored.UID)
			t.Log("restored deleted component from receipt after restart")
		}
		live, err := k.NetworkingV1().NetworkPolicies("").List(ctx, meta.ListOptions{})
		require.NoError(t, err)
		for _, name := range []string{"os-network", "os-framework", "os-platform", "os-gateway", "os-mesh", "os-protected", "user-space-first", "user-system-first", lateName} {
			ns, err := k.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
			require.NoError(t, err)
			require.NotContains(t, ns.Labels, "access.olares.io/network-uid")
			bindings, err := k.RbacV1().RoleBindings(name).List(ctx, meta.ListOptions{})
			require.NoError(t, err)
			for _, binding := range bindings.Items {
				require.NotEqual(t, "olares-network-writer", binding.Name)
			}
		}
		for _, p := range live.Items {
			require.Equal(t, policy.Name, p.Labels["app.kubernetes.io/managed-by"])
		}
		hs, err := k.NetworkingV1().NetworkPolicies("os-network").Get(ctx, "olares-headscale-ingress", meta.GetOptions{})
		require.NoError(t, err)
		if headscaleUID == "" {
			headscaleUID = string(hs.UID)
		} else {
			require.Equal(t, headscaleUID, string(hs.UID))
		}
		classes := map[string]string{}
		for _, np := range live.Items {
			pair := np.Labels["access.olares.io/network-class"] + "/" + np.Labels["access.olares.io/http-compat"]
			var want string
			switch np.Name {
			case "olares-headscale-ingress", "olares-headscale-lldap-ingress", "olares-zot-from-l4-gateway":
				want = "http-compat/direct"
			case "opentelemetry-collector-np", "system-provider-np":
				want = "http-compat/mixed"
			case "files-np", "olares-headscale-nats-ingress", "olares-headscale-postgres-ingress":
				want = "non-mesh/none"
			case "system-middleware-np", "olares-fixture":
				want = "non-mesh/mixed"
			case "mesh-control", "integration-mesh-inbound", "infisical-mesh-inbound", "mesh-inbound", "others-np", "mesh-webhooks":
				want = "baseline/none"
			case "underlayer-system-np", "os-system-np", "os-network-np", "os-protected-np", "user-space-np", "user-system-np", "allow-app-gateway-caller-jwt-jwks":
				want = "baseline/mixed"
			default:
				t.Fatal(np.Name)
			}
			require.Equal(t, want, pair, np.Name)
			classes[np.Namespace+"/"+np.Name] = pair
		}
		classesRaw, err := json.Marshal(classes)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("classes-%v-%d.json", seed, attempt)), classesRaw, 0600))
		specs := map[string]net.NetworkPolicySpec{}
		for _, policy := range live.Items {
			specs[policy.Namespace+"/"+policy.Name] = policy.Spec
		}
		snapshots = append(snapshots, specs)
		payload, err := json.Marshal(specs)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("live-%v-%d.json", seed, attempt)), payload, 0600))
		if wantPort == 0 {
			_, err = k.NetworkingV1().NetworkPolicies("os-platform").Get(ctx, "olares-fixture", meta.GetOptions{})
			require.True(t, apierrors.IsNotFound(err))
		}
		require.Len(t, live.Items, wantCount)
		t.Logf("Helm revision %d has %d reconciled policies", attempt, len(live.Items))
		// Readiness can transiently drop after the preceding drift injection.
		require.Eventually(t, func() bool { return probe() == 200 }, 10*time.Second, 100*time.Millisecond)
		probeBeforeShutdown := probe()
		require.NoError(t, process.Process.Signal(syscall.SIGTERM))
		require.NoError(t, process.Wait())
		allDeployments, err := deployments.List(ctx, meta.ListOptions{})
		require.NoError(t, err)
		require.Len(t, allDeployments.Items, 1)
		require.Equal(t, policy.Name, allDeployments.Items[0].Name)
		containers := allDeployments.Items[0].Spec.Template.Spec.Containers
		require.Len(t, containers, 1)
		resources := containers[0].Resources
		require.EqualValues(t, 45, resources.Requests.Cpu().MilliValue())
		require.EqualValues(t, 128<<20, resources.Requests.Memory().Value())
		require.EqualValues(t, 512<<20, resources.Limits.Memory().Value())
		require.NotContains(t, resources.Limits, core.ResourceCPU)
		_, err = k.CoreV1().ServiceAccounts(control).Get(ctx, "olares-network-registrar", meta.GetOptions{})
		require.True(t, apierrors.IsNotFound(err))
		require.Empty(t, wizard.host.command)
		require.Regexp(t, `^beclab/app-service@sha256:[0-9a-f]{64}$`, containers[0].Image)
		require.Equal(t, 200, probeBeforeShutdown)
		_, err = k.CoreV1().Secrets(control).Get(ctx, fmt.Sprintf("sh.helm.release.v1.%s.v%d", policy.Chart, attempt), meta.GetOptions{})
		require.NoError(t, err)
	}
	require.NoFileExists(t, filepath.Join(wizard.dir, "wizard/config/traffic-policy-controller/components.json"))
	return snapshots
}

func verifyMeshAdmission(t *testing.T, k kubernetes.Interface) {
	t.Helper()
	ctx := t.Context()
	ns := "os-framework"
	vap, err := k.AdmissionregistrationV1().ValidatingAdmissionPolicies().Get(ctx, "olares-mesh-transport", meta.GetOptions{})
	require.NoError(t, err)
	if vap.Status.TypeChecking != nil {
		require.Empty(t, vap.Status.TypeChecking.ExpressionWarnings)
	}
	_, err = k.CoreV1().ServiceAccounts(ns).Create(ctx, &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "mesh-probe"}}, meta.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		require.NoError(t, err)
	}
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "mesh-probe", Labels: map[string]string{"linkerd.io/control-plane-ns": "os-mesh"}, Annotations: map[string]string{"linkerd.io/inject": "enabled", "linkerd.io/proxy-version": "test", "config.linkerd.io/default-inbound-policy": "all-authenticated"}}, Spec: core.PodSpec{ServiceAccountName: "mesh-probe", Containers: []core.Container{{Name: "app", Image: "test"}, {Name: "linkerd-proxy", Image: "test", Ports: []core.ContainerPort{{ContainerPort: 4143, Protocol: core.ProtocolTCP}}}}}}
	submit := func(p *core.Pod) error {
		_, err := k.CoreV1().Pods(ns).Create(ctx, p, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
		return err
	}
	require.NoError(t, submit(p))
	bare := p.DeepCopy()
	bare.Labels = nil
	bare.Annotations = nil
	bare.Spec.Containers = bare.Spec.Containers[:1]
	require.NoError(t, submit(bare))
	_, err = k.CoreV1().ServiceAccounts(ns).Create(ctx, &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "market-sa"}}, meta.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		require.NoError(t, err)
	}
	bare.Spec.ServiceAccountName = "market-sa"
	require.ErrorContains(t, submit(bare), "olares-mesh-transport")
	native := p.DeepCopy()
	native.Spec.InitContainers = native.Spec.Containers[1:]
	restart := core.ContainerRestartPolicyAlways
	native.Spec.InitContainers[0].RestartPolicy = &restart
	native.Spec.Containers = native.Spec.Containers[:1]
	require.NoError(t, submit(native))
	for index, change := range []func(*core.Pod){
		func(p *core.Pod) { p.Spec.HostNetwork = true },
		func(p *core.Pod) { p.Spec.Containers = p.Spec.Containers[:1] },
		func(p *core.Pod) { p.Labels = nil },
		func(p *core.Pod) { p.Annotations["linkerd.io/inject"] = "disabled" },
		func(p *core.Pod) { p.Annotations["config.linkerd.io/default-inbound-policy"] = "all-unauthenticated" },
		func(p *core.Pod) { p.Annotations["config.linkerd.io/skip-inbound-ports"] = "9091" },
		func(p *core.Pod) { p.Annotations["config.linkerd.io/skip-outbound-ports"] = "81" },
		func(p *core.Pod) { p.Annotations["config.linkerd.io/opaque-ports"] = "8080" },
		func(p *core.Pod) { p.Annotations["config.linkerd.io/skip-subnets"] = "10.0.0.0/8" },
	} {
		bad := p.DeepCopy()
		change(bad)
		require.ErrorContains(t, submit(bad), "olares-mesh-transport", "mutation %d", index)
	}
}

// Exercise the packaged Pod template against the active admission guards.
// The pre-mesh provider must never use Infisical's service account.
func verifyIntegrationProvider(t *testing.T, k kubernetes.Interface, dir string) {
	t.Helper()
	const ns = "os-protected"
	const account = "integration-provider"
	raw, err := os.ReadFile(filepath.Join(dir, "wizard/config/os-framework/templates/deploy/integration_deploy.yaml"))
	require.NoError(t, err)
	s := strings.ReplaceAll(string(raw), "{{ $namespace }}", ns)
	docs := strings.Split(s, "\n---\n")
	require.Len(t, docs, 6)
	decode := func(i int, v any) {
		require.NoError(t, yaml.NewYAMLOrJSONDecoder(strings.NewReader(docs[i]), 4096).Decode(v))
	}
	var sa core.ServiceAccount
	decode(1, &sa)
	require.Equal(t, ns, sa.Namespace)
	require.Equal(t, account, sa.Name)
	_, err = k.CoreV1().ServiceAccounts(ns).Create(t.Context(), &sa, meta.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		require.NoError(t, err)
	}
	var d apps.Deployment
	decode(2, &d)
	require.Equal(t, ns, d.Namespace)
	require.Equal(t, account, d.Spec.Template.Spec.ServiceAccountName)
	var binding rbac.ClusterRoleBinding
	decode(5, &binding)
	require.Equal(t, []rbac.Subject{{Kind: "ServiceAccount", Namespace: ns, Name: account}}, binding.Subjects)
	require.Equal(t, "backend:protected:integration-provider", binding.RoleRef.Name)
	p := &core.Pod{ObjectMeta: d.Spec.Template.ObjectMeta, Spec: d.Spec.Template.Spec}
	p.Name = "integration-provider-probe"
	_, err = k.CoreV1().Pods(ns).Create(t.Context(), p, meta.CreateOptions{DryRun: []string{meta.DryRunAll}, FieldValidation: meta.FieldValidationStrict})
	require.NoError(t, err)
	_, err = k.CoreV1().ServiceAccounts(ns).Create(t.Context(), &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "infisical-sa"}}, meta.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		require.NoError(t, err)
	}
	p.Spec.ServiceAccountName = "infisical-sa"
	_, err = k.CoreV1().Pods(ns).Create(t.Context(), p, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
	require.ErrorContains(t, err, "olares-mesh-transport")
}
