package terminus

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io/fs"
	"io/ioutil"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/version"

	"github.com/beclab/Olares/cli/pkg/storage"
	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	bootstraptpl "github.com/beclab/Olares/cli/pkg/bootstrap/os/templates"
	"github.com/beclab/Olares/cli/pkg/clientset"
	"github.com/beclab/Olares/cli/pkg/core/action"
	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	"github.com/beclab/Olares/cli/pkg/terminus/templates"
	agwconfig "github.com/beclab/Olares/framework/app-gateway/pkg/config"

	"github.com/beclab/Olares/cli/pkg/common"
	cc "github.com/beclab/Olares/cli/pkg/core/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/logger"
	"github.com/beclab/Olares/cli/pkg/core/util"
	"github.com/beclab/Olares/cli/pkg/files"
	"github.com/beclab/Olares/cli/pkg/utils"

	"github.com/pkg/errors"
)

func affectedGateway(s corev1.ContainerStatus) bool {
	tag := regexp.MustCompile(`(?:^|/)tailscale/tailscale:v([0-9]+\.[0-9]+\.[0-9]+)(?:@sha256:[0-9a-f]{64})?$`).FindStringSubmatch(s.Image)
	if s.Name != "tailscale" || !s.Ready || s.State.Running == nil || tag == nil {
		return false
	}
	v, err := semver.StrictNewVersion(tag[1])
	return err == nil && v.GreaterThanEqual(semver.MustParse("1.100.0"))
}

// Read the native IPv4 hooks and the legacy Felix mangle rules in one host namespace.
const masterMarkProbe = `test "$NODENAME" = "$1" && test -z "${FELIX_IPTABLESMARKMASK:-}" || exit 0
nft -ns list ruleset || printf '\0'
iptables-legacy-save -t mangle`

func masterMarkConflict(snapshot string) bool {
	nft, legacy, ok := strings.Cut(snapshot, "\n*mangle\n")
	firstRules := func(table, chain, rules string) bool {
		body := regexp.MustCompile(`(?ms)^table ip ` + table + ` \{\n.*?^}`).FindString(nft)
		return regexp.MustCompile(`(?m)^[ \t]*chain ` + chain + ` \{\n[ \t]+` + rules + `[ \t]*$`).MatchString(body)
	}
	const next = `[ \t]*\n[ \t]+`
	const mark = `meta mark & 0x0*ff0000 == 0x0*40000 (?:counter )?`
	legacy = regexp.MustCompile(` -m comment --comment "cali:[^"\n]*"`).ReplaceAllString(legacy, "")
	// These stock returns do not match a packet carrying the Tailscale forwarding mark.
	legacy = regexp.MustCompile(`(?m)^-A cali-POSTROUTING -m mark (?:--mark 0x10000/0x10000|! --mark 0x0/0xfff00000) -j RETURN$`).ReplaceAllString(legacy, "")
	return ok && !regexp.MustCompile(`\bmark & 0x0*ff00\b`).MatchString(nft) &&
		firstRules("filter", "FORWARD", `type filter hook forward priority (?:0|filter); policy accept;`+next+`(?:counter )?jump ts-forward`) &&
		firstRules("filter", "ts-forward", `iifname "ts-olares\*?" (?:counter )?meta mark set meta mark & 0xff0[04]ffff \| 0x0*40000`+next+mark+`accept`) &&
		firstRules("nat", "POSTROUTING", `type nat hook postrouting priority (?:100|srcnat); policy accept;`+next+`(?:counter )?jump ts-postrouting`) &&
		firstRules("nat", "ts-postrouting", mark+`masquerade`) &&
		regexp.MustCompile(`(?m)^-A POSTROUTING .*$`).FindString(legacy) == "-A POSTROUTING -j cali-POSTROUTING" &&
		regexp.MustCompile(`(?m)^-A cali-POSTROUTING .*$`).FindString(legacy) == "-A cali-POSTROUTING -j MARK --set-xmark 0x0/0xf0000"
}

type EnsureMasterCalicoMark struct{ common.KubeAction }

func (a *EnsureMasterCalicoMark) Execute(runtime connector.Runtime) (err error) {
	if !runtime.GetSystemInfo().IsLinux() || a.KubeConf.Cluster.Network.Plugin != common.Calico {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	kube, err := clientset.NewKubeClient()
	if err != nil {
		return err
	}
	pods := kube.Kubernetes().CoreV1().Pods
	gateways, err := pods("os-network").List(ctx, metav1.ListOptions{LabelSelector: "app=tailscale"})
	if err != nil || len(gateways.Items) != 1 {
		return err
	}
	gw := &gateways.Items[0]
	statuses := slices.Concat(gw.Status.InitContainerStatuses, gw.Status.ContainerStatuses)
	if !gw.Spec.HostNetwork || gw.DeletionTimestamp != nil || !slices.ContainsFunc(statuses, affectedGateway) {
		return nil
	}
	node, err := kube.Kubernetes().CoreV1().Nodes().Get(ctx, gw.Spec.NodeName, metav1.GetOptions{})
	if err != nil || !(metav1.HasLabel(node.ObjectMeta, "node-role.kubernetes.io/control-plane") || metav1.HasLabel(node.ObjectMeta, "node-role.kubernetes.io/master")) {
		return err
	}
	calico, err := pods("kube-system").List(ctx, metav1.ListOptions{LabelSelector: "k8s-app=calico-node", FieldSelector: "spec.nodeName=" + node.Name})
	if err != nil || len(calico.Items) != 1 || !calico.Items[0].Spec.HostNetwork || calico.Items[0].DeletionTimestamp != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, common.CommandKubectl, "exec", "--server", kube.Config().Host, "-n", "kube-system", calico.Items[0].Name,
		"-c", "calico-node", "--", "sh", "-ec", masterMarkProbe, "probe", node.Name).Output()
	if _, legacy, fallback := strings.Cut(string(out), "\x00"); err == nil && fallback {
		bootID, readErr := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if readErr != nil || node.Status.NodeInfo.BootID == "" || strings.TrimSpace(string(bootID)) != node.Status.NodeInfo.BootID {
			return fmt.Errorf("host nft fallback must run on gateway %q", node.Name)
		}
		host, probeErr := runtime.GetRunner().SudoCmdContext(ctx, fmt.Sprintf("PATH+=:/usr/sbin:/sbin; (command -v nft >/dev/null || %s install -y nftables >&2) && nft -ns list ruleset", runtime.GetSystemInfo().GetPkgManager()), false, false)
		out, err = []byte(host+"\n"+legacy), probeErr
	}
	if err != nil || !masterMarkConflict(string(out)) {
		return errors.Wrapf(err, "cannot read gateway rules; run on %q and check host nft and the calico-node logs", node.Name)
	}
	defer func() {
		if err == nil {
			const verify = `until rules=$("$@" | sed -E 's/ -m comment --comment "cali:[^"]*"//g' | awk '/^-A POSTROUTING / && !hook++ || /^-A cali-POSTROUTING -j MARK /') &&
[[ $rules == $'-A POSTROUTING -j cali-POSTROUTING\n-A cali-POSTROUTING -j MARK --set-xmark 0x0/0x78' ]]; do sleep 2; done`
			err = exec.CommandContext(ctx, "timeout", "60", "/bin/bash", "-o", "pipefail", "-c", verify, "verify", common.CommandKubectl, "exec", "--server", kube.Config().Host, "-n", "kube-system", calico.Items[0].Name, "-c", "calico-node", "--", "iptables-legacy-save", "-t", "mangle").Run()
		}
		err = errors.Wrapf(err, "Calico mark mask unconfirmed on %[1]s (expected clear mask 0x78); run kubectl get felixconfiguration default node.%[1]s -o yaml and kubectl -n kube-system logs %[2]s -c calico-node", node.Name, calico.Items[0].Name)
	}()
	api := kube.CtrlRuntime()
	var config *unstructured.Unstructured
	for _, name := range []string{"default", "node." + node.Name} {
		config = &unstructured.Unstructured{Object: map[string]any{"apiVersion": "crd.projectcalico.org/v1", "kind": "FelixConfiguration"}}
		config.SetName(name)
		if err := client.IgnoreNotFound(api.Get(ctx, client.ObjectKey{Name: name}, config)); err != nil {
			return err
		}
		if _, set, err := unstructured.NestedFieldNoCopy(config.Object, "spec", "iptablesMarkMask"); set || err != nil {
			return err
		}
	}
	if err := unstructured.SetNestedField(config.Object, int64(0x7f000ff8), "spec", "iptablesMarkMask"); err != nil {
		return err
	}
	if config.GetResourceVersion() == "" {
		return api.Create(ctx, config)
	}
	return api.Update(ctx, config)
}

type GetOlaresVersion struct {
}

func (t *GetOlaresVersion) Execute() (string, error) {
	var kubectlpath, err = util.GetCommand(common.CommandKubectl)
	if err != nil {
		return "", fmt.Errorf("kubectl not found, Olares might not be installed.")
	}

	var ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", fmt.Sprintf("%s get terminus -o jsonpath='{.items[*].spec.version}'", kubectlpath))
	cmd.WaitDelay = 3 * time.Second
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", errors.Wrap(errors.WithStack(err), "get Olares version failed")
	}

	if version := string(output); version == "" {
		return "", fmt.Errorf("Olares might not be installed.")
	} else {
		return version, nil
	}
}

// systemComponentsConfig resolves the system namespaces that a vendored build
// is allowed to relocate.
func systemComponentsConfig() systemcomponents.Config {
	return systemcomponents.Config{
		MeshNamespace:    agwconfig.LinkerdNamespace(),
		GatewayNamespace: agwconfig.Namespace(),
	}
}

// CheckSystemComponentsReady waits for the Olares system components to be
// ready, by comparing the ready replicas of their Deployments, StatefulSets and
// DaemonSets against the desired ones.
//
// This is deliberately not a scan of every pod in the system namespaces. Such a
// scan can only judge pods that already exist, so it accepts a component whose
// workload was never created or was scaled to zero, and it cannot tell an
// Olares workload apart from an installed app sharing the user's namespace.
type CheckSystemComponentsReady struct {
	common.KubeAction

	// Components limits the check to a subset of the registry. When empty every
	// component of the installation is checked.
	Components []systemcomponents.Component

	// Node limits pod level assertions to a single node. Use it after
	// restarting or re-addressing one node, when the rest of the cluster is not
	// the concern.
	Node string

	// WaitInterval enables polling within the same three-minute check budget.
	WaitInterval time.Duration
}

func (t *CheckSystemComponentsReady) Execute(_ connector.Runtime) error {
	kubeClient, err := clientset.NewKubeClient()
	if err != nil {
		return errors.Wrap(err, "failed to create kube client")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	return t.check(ctx, kubeClient.CtrlRuntime())
}

func (t *CheckSystemComponentsReady) check(ctx context.Context, kubeClient client.Client) error {
	components := t.Components
	if len(components) == 0 {
		components = systemcomponents.All(systemComponentsConfig())
	}

	check := func(ctx context.Context) error {
		checker := systemcomponents.NewChecker(systemcomponents.NewClientSource(kubeClient))
		if t.Node != "" {
			checker.OnNode(t.Node)
		}
		return checker.Check(ctx, components)
	}

	if t.WaitInterval > 0 {
		return systemcomponents.Wait(ctx, t.WaitInterval, check)
	}
	return check(ctx)
}

type Download struct {
	common.KubeAction
	Version     string
	BaseDir     string
	CDNService  string
	UrlOverride string
	ReleaseID   string
}

func (t *Download) Execute(runtime connector.Runtime) error {
	if t.UrlOverride == "" && t.KubeConf.Arg.OlaresVersion == "" {
		return errors.New("unknown version to download")
	}

	var stem string
	if t.ReleaseID != "" {
		stem = fmt.Sprintf("install-wizard-v%s.%s", t.Version, t.ReleaseID)
	} else {
		stem = fmt.Sprintf("install-wizard-v%s", t.Version)
	}
	wizard := &files.KubeBinary{
		ID:       "install-wizard",
		Type:     files.WIZARD,
		BaseDir:  filepath.Join(runtime.GetBaseDir(), "versions", fmt.Sprintf("v%s", t.Version)),
		FileName: fmt.Sprintf("%s.tar.gz", stem),
	}

	if t.UrlOverride == "" {
		md5URL, _ := url.JoinPath(wizard.GetDownloadMirrors(t.CDNService), version.VENDOR_REPO_PATH, fmt.Sprintf("%s.md5sum.txt", stem))
		var fetchMd5 = fmt.Sprintf("curl -sSfL %s |awk '{print $1}'", md5URL)
		md5sum, err := runtime.GetRunner().Cmd(fetchMd5, false, false)
		if err != nil {
			return errors.New("get md5sum failed")
		}
		wizard.Url, _ = url.JoinPath(wizard.GetDownloadMirrors(t.CDNService), version.VENDOR_REPO_PATH, fmt.Sprintf("%s.tar.gz", stem))
		wizard.CheckMd5Sum = true
		wizard.Md5sum = md5sum
	} else {
		wizard.CheckMd5Sum = false
		wizard.Url = t.UrlOverride
		util.RemoveFile(wizard.Path())
	}

	if err := wizard.CreateBaseDir(); err != nil {
		return errors.Wrapf(errors.WithStack(err), "create file %s base dir failed", wizard.FileName)
	}

	var exists = util.IsExist(wizard.Path())
	if exists {
		if err := wizard.Md5Check(); err == nil {
			// file exists, re-unpack
			return util.Untar(wizard.Path(), wizard.BaseDir)
		} else {
			logger.Error(err)
		}

		util.RemoveFile(wizard.Path())
	}

	logger.Infof("%s downloading %s %s ...", common.LocalHost, wizard.ID, wizard.Version)
	if err := wizard.Download(); err != nil {
		return fmt.Errorf("Failed to download %s binary: %s error: %w ", wizard.ID, wizard.Url, err)
	}

	return util.Untar(wizard.Path(), wizard.BaseDir)
}

func copyWizard(wizardPath string, np string, runtime connector.Runtime) {
	if util.IsExist(np) {
		util.RemoveDir(np)
	} else {
		// util.Mkdir(np)
	}
	_, err := runtime.GetRunner().Cmd(fmt.Sprintf("cp -a %s %s", wizardPath, np), false, false)
	if err != nil {
		logger.Errorf("copy -a %s to %s failed", wizardPath, np)
	}
}

type PrepareFinished struct {
	common.KubeAction
}

func (t *PrepareFinished) Execute(runtime connector.Runtime) error {
	var preparedFile = filepath.Join(runtime.GetBaseDir(), common.TerminusStateFilePrepared)
	return util.WriteFile(preparedFile, []byte(t.KubeConf.Arg.OlaresVersion), cc.FileMode0644)
	// if _, err := runtime.GetRunner().Cmd(fmt.Sprintf("touch %s", preparedFile), false, true); err != nil {
	// 	return err
	// }
	// return nil
}

type WriteReleaseFile struct {
	common.KubeAction
	WithoutName bool
}

func (t *WriteReleaseFile) Execute(runtime connector.Runtime) error {
	if util.IsExist(common.OlaresReleaseFile) {
		logger.Debugf("found existing release file: %s, overriding ...", common.OlaresReleaseFile)
	}
	return t.KubeConf.Arg.SaveReleaseInfo(t.WithoutName)
}

type RemoveReleaseFile struct {
	common.KubeAction
}

func (t *RemoveReleaseFile) Execute(runtime connector.Runtime) error {
	err := os.Remove(common.OlaresReleaseFile)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

type CheckPrepared struct {
	common.KubeAction
	Force bool
	// ForJoin tightens the check for a node that is about to join an existing
	// cluster: such a node must be prepared for exactly the cluster's version
	// and must not already run Olares itself. The install path deliberately
	// keeps the laxer existence-only behavior so a partially completed install
	// can still be resumed.
	ForJoin bool
}

func (t *CheckPrepared) Execute(runtime connector.Runtime) error {
	baseDir := runtime.GetBaseDir()
	preparedPath := filepath.Join(baseDir, common.TerminusStateFilePrepared)
	installedPath := filepath.Join(baseDir, common.TerminusStateFileInstalled)

	// A completed installation also retains the prepare marker, so it must be
	// checked first. Joining an already-running Olares node is never safe.
	//
	// The plain uninstall is enough: it reverts to the prepare state, which the
	// join can then reuse as is when the version matches, or tear down further
	// on its own when it does not. Asking for --all here would throw away a
	// usable prepare state and force another full download.
	if t.ForJoin && utils.IsExist(installedPath) {
		return errors.Errorf(
			"this node already has Olares installed (version: %s); refusing to join it to another cluster\n"+
				"run 'sudo olares-cli uninstall' on this node first",
			utils.StateFileVersion(installedPath))
	}

	if utils.IsExist(preparedPath) {
		if !t.ForJoin {
			t.PipelineCache.Set(common.CachePreparedState, true)
			return nil
		}
		targetVersion := t.KubeConf.Arg.OlaresVersion
		preparedVersion := utils.StateFileVersion(preparedPath)
		if preparedVersion == targetVersion {
			t.PipelineCache.Set(common.CachePreparedState, true)
			return nil
		}
		if preparedVersion == "" {
			preparedVersion = "unknown"
		}
		return errors.Errorf(
			"this node was prepared for Olares %s, but %s is required to join this cluster\n"+
				"run 'sudo olares-cli node join' instead: it replaces an incompatible prepare state with the cluster's version on its own",
			preparedVersion, targetVersion)
	}

	if !t.Force {
		return nil
	}

	if t.ForJoin {
		return errors.New(
			"this node is not prepared; Olares dependencies must be installed to the 'prepare' state before joining a cluster\n" +
				"run 'sudo olares-cli node join' instead: it prepares this node for the cluster's version on its own")
	}

	return errors.New("Olares dependencies is not prepared, refuse to continue")
}

type CheckInstalled struct {
	common.KubeAction
	Force bool
}

func (t *CheckInstalled) Execute(runtime connector.Runtime) error {
	var installedPath = filepath.Join(runtime.GetBaseDir(), common.TerminusStateFileInstalled)

	if utils.IsExist(installedPath) {
		t.PipelineCache.Set(common.CacheInstalledState, true)
	} else if t.Force {
		return errors.New("Olares is not installed, refuse to continue")
	}

	return nil
}

type InstallFinished struct {
	common.KubeAction
}

func (t *InstallFinished) Execute(runtime connector.Runtime) error {
	var content = fmt.Sprintf("%s %s", t.KubeConf.Arg.OlaresVersion, t.KubeConf.Arg.Kubetype)
	var phaseState = path.Join(runtime.GetBaseDir(), common.TerminusStateFileInstalled)
	if err := util.WriteFile(phaseState, []byte(content), cc.FileMode0644); err != nil {
		return err
	}
	return nil
}

type DeleteUpgradeFiles struct {
	common.KubeAction
}

func (d *DeleteUpgradeFiles) Execute(runtime connector.Runtime) error {
	baseDir := runtime.GetBaseDir()

	files, err := os.ReadDir(baseDir)
	if err != nil {
		return errors.Wrapf(err, "failed to read directory %s", baseDir)
	}

	for _, file := range files {
		if strings.HasPrefix(file.Name(), "upgrade.") {
			filePath := path.Join(baseDir, file.Name())
			if err := os.RemoveAll(filePath); err != nil && !os.IsNotExist(err) {
				logger.Warnf("failed to delete %s: %v", filePath, err)
			}
		}
	}

	return nil
}

type DeleteWizardFiles struct {
	common.KubeAction
}

func (d *DeleteWizardFiles) Execute(runtime connector.Runtime) error {
	var locations = []string{
		path.Join(runtime.GetInstallerDir(), cc.BuildFilesCacheDir),
		runtime.GetWorkDir(),
		path.Join(runtime.GetInstallerDir(), cc.LogsDir, cc.InstallLogFile),
	}

	for _, location := range locations {
		if util.IsExist(location) {
			runtime.GetRunner().SudoCmd(fmt.Sprintf("rm -rf %s", location), false, true)
		}
	}
	return nil
}

type SystemctlCommand struct {
	common.KubeAction
	UnitNames           []string
	Command             string
	DaemonReloadPreExec bool
}

func (a *SystemctlCommand) Execute(runtime connector.Runtime) error {
	if a.DaemonReloadPreExec {
		if _, err := runtime.GetRunner().SudoCmd("systemctl daemon-reload", false, true); err != nil {
			return errors.Wrap(errors.WithStack(err), "systemctl reload failed")
		}
	}
	for _, unitName := range a.UnitNames {
		cmd := fmt.Sprintf("systemctl %s %s", a.Command, unitName)
		if _, err := runtime.GetRunner().SudoCmd(cmd, false, true); err != nil {
			return errors.Wrapf(err, "failed to execute command: %s", cmd)
		}
	}

	return nil
}

// PrepareFilesForETCDIPChange simply copies the current CA cert and key
// to the work directory of Installer,
// so that after the regeneration is done,
// all other certs and keys is replaced with a new one
// but issued by the same CA
type PrepareFilesForETCDIPChange struct {
	common.KubeAction
}

func (a *PrepareFilesForETCDIPChange) Execute(runtime connector.Runtime) error {
	srcCertsDir := "/etc/ssl/etcd/ssl"
	dstCertsDir := filepath.Join(runtime.GetWorkDir(), "/pki/etcd")
	if err := util.RemoveDir(dstCertsDir); err != nil {
		return errors.Wrap(err, "failed to clear work directory for etcd certs")
	}
	if err := util.Mkdir(dstCertsDir); err != nil {
		return errors.Wrap(err, "failed to create work directory for etcd certs")
	}
	return filepath.WalkDir(srcCertsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasPrefix(filepath.Base(path), "ca") {
			if err := util.CopyFileToDir(path, dstCertsDir); err != nil {
				return err
			}
		}
		return nil
	})
}

type PrepareFilesForK8sIPChange struct {
	common.KubeAction
}

func (a *PrepareFilesForK8sIPChange) Execute(runtime connector.Runtime) error {
	k8sConfDir := "/etc/kubernetes"
	return filepath.WalkDir(k8sConfDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if filepath.Ext(path) == ".conf" {
			logger.Debugf("removing %s", path)
			return util.RemoveFile(path)
		}
		if filepath.Base(path) == "kubeadm-config.yaml" {
			logger.Debugf("removing %s", path)
			return util.RemoveFile(path)
		}
		if strings.Contains(path, "pki") && !strings.HasPrefix(filepath.Base(path), "ca") {
			logger.Debugf("removing %s", path)
			return util.RemoveFile(path)
		}
		return nil
	})
}

type RegenerateFilesForK8s struct {
	common.KubeAction
}

func (a *RegenerateFilesForK8s) Execute(runtime connector.Runtime) error {
	initCmd := "/usr/local/bin/kubeadm init --config=/etc/kubernetes/kubeadm-config.yaml --skip-phases=preflight,mark-control-plane,bootstrap-token,addon,show-join-command"

	if _, err := runtime.GetRunner().SudoCmd(initCmd, false, false); err != nil {
		return err
	}
	return nil
}

type DeleteAllPods struct {
	common.KubeAction
	Node string
}

func (a *DeleteAllPods) Execute(runtime connector.Runtime) error {
	kubectlpath, err := util.GetCommand(common.CommandKubectl)
	if err != nil {
		return fmt.Errorf("kubectl not found")
	}
	var cmd = fmt.Sprintf("%s delete pod --all-namespaces -l tier!=control-plane", kubectlpath)
	if a.Node != "" {
		cmd += fmt.Sprintf(" --field-selector spec.nodeName=%s", a.Node)
	}
	if _, err := runtime.GetRunner().SudoCmd(cmd, false, true); err != nil {
		return err
	}

	return nil
}

type DeletePodsUsingHostIP struct {
	common.KubeAction
}

func (a *DeletePodsUsingHostIP) Execute(runtime connector.Runtime) error {
	kubeConfig, err := ctrl.GetConfig()
	if err != nil {
		return errors.Wrap(err, "failed to load kubeconfig")
	}
	kubeClient, err := kubernetes.NewForConfig(kubeConfig)
	if err != nil {
		return errors.Wrap(err, "failed to create kube client")
	}

	targetPods, err := getPodsUsingHostIP(kubeClient)
	if err != nil {
		return errors.Wrap(err, "failed to get pods using host IP")
	}
	var waitRecreationPodsCount int
	for _, pod := range targetPods {
		logger.Infof("restarting pod %s/%s that's using host IP", pod.Namespace, pod.Name)
		err = kubeClient.CoreV1().Pods(pod.Namespace).Delete(context.Background(), pod.Name, metav1.DeleteOptions{})
		if err != nil && !kerrors.IsNotFound(err) {
			return errors.Wrap(err, "failed to delete pod")
		}

		// pods not created by any owner resource
		// may not be recreated immediately and should not be waited
		if len(pod.OwnerReferences) > 0 {
			waitRecreationPodsCount++
		}
	}
	a.PipelineCache.Set(common.CacheCountPodsWaitForRecreation, waitRecreationPodsCount)

	// try our best to wait for the pods to be actually deleted
	// to avoid the next module getting the pods with a still running phase
	err = waitForPodsToBeGone(kubeClient, targetPods, 3*time.Minute)
	if err != nil {
		logger.Warnf("failed to wait for pods to be gone: %v, will delay and skip", err)
		time.Sleep(60 * time.Second)
		return nil
	}

	return nil
}

type WaitForPodsUsingHostIPRecreate struct {
	common.KubeAction
}

func (a *WaitForPodsUsingHostIPRecreate) Execute(runtime connector.Runtime) error {
	count, ok := a.PipelineCache.GetMustInt(common.CacheCountPodsWaitForRecreation)
	if !ok {
		return errors.New("failed to get the count of pods using host IP")
	}
	kubeConfig, err := ctrl.GetConfig()
	if err != nil {
		return errors.Wrap(err, "failed to load kubeconfig")
	}
	kubeClient, err := kubernetes.NewForConfig(kubeConfig)
	if err != nil {
		return errors.Wrap(err, "failed to create kube client")
	}

	targetPods, err := getPodsUsingHostIP(kubeClient)
	if err != nil {
		return errors.Wrap(err, "failed to get pods using host IP")
	}
	if len(targetPods) < count {
		return errors.New("waiting for pods using host IP to be recreated")
	}
	return nil
}

func getPodsUsingHostIP(kubeClient kubernetes.Interface) ([]*corev1.Pod, error) {
	pods, err := kubeClient.CoreV1().Pods(corev1.NamespaceAll).List(context.Background(), metav1.ListOptions{})
	if err != nil || len(pods.Items) == 0 {
		return nil, errors.Wrap(err, "failed to list pods")
	}
	var targetPods []*corev1.Pod
	for _, pod := range pods.Items {
		if podIsUsingHostIP(&pod) {
			targetPods = append(targetPods, &pod)
		}
	}
	return targetPods, nil
}

func podIsUsingHostIP(pod *corev1.Pod) bool {
	if pod == nil {
		return false
	}
	if pod.Spec.HostNetwork == true {
		return true
	}

	// coredns also counts as a pod using host ip
	// because the local network's gateway is often used as its upstream DNS server,
	// and it needs to be updated in case of a cidr change
	if pod.Namespace == "kube-system" && pod.Labels["k8s-app"] == "kube-dns" {
		return true
	}
	var allContainers []corev1.Container
	allContainers = append(allContainers, pod.Spec.Containers...)
	allContainers = append(allContainers, pod.Spec.InitContainers...)
	for _, container := range allContainers {
		for _, env := range container.Env {
			if env.ValueFrom != nil && env.ValueFrom.FieldRef != nil && env.ValueFrom.FieldRef.FieldPath == "status.hostIP" {
				return true
			}
		}
	}
	return false
}

func waitForPodsToBeGone(kubeClient *kubernetes.Clientset, pods []*corev1.Pod, timeout time.Duration) error {
	for _, pod := range pods {
		pod, err := kubeClient.CoreV1().Pods(pod.Namespace).Get(context.Background(), pod.Name, metav1.GetOptions{})
		if kerrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return errors.Wrap(err, "failed to check if pod exists")
		}
		watchOptions := metav1.ListOptions{
			FieldSelector:   fields.OneTermEqualSelector("metadata.name", pod.Name).String(),
			ResourceVersion: pod.GetResourceVersion(),
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		watcher, err := kubeClient.CoreV1().Pods(pod.Namespace).Watch(ctx, watchOptions)
		if err != nil {
			return errors.Wrapf(err, "failed to watch pod %s for deletion", client.ObjectKeyFromObject(pod).String())
		}
		defer watcher.Stop()
		watchChan := watcher.ResultChan()
		for {
			event, ok := <-watchChan
			if !ok || event.Type == watch.Error {
				if !ok {
					err = errors.New("watch channel closed unexpectedly")
				} else {
					err = kerrors.FromObject(event.Object)
				}
				return errors.Wrapf(err, "failed to watch pod %s for deletion", client.ObjectKeyFromObject(pod).String())
			}
			if event.Type == watch.Deleted {
				break
			}
		}
	}
	return nil
}

type UpdateKubeKeyHosts struct {
	common.KubeAction
}

func (a *UpdateKubeKeyHosts) Execute(runtime connector.Runtime) error {

	scriptPath := filepath.Join(runtime.GetWorkDir(), "change-ip-scripts", "update-kubekey-hosts.sh")
	tplAction := &action.Template{
		Name:     "GenerateHostsUpdateScript",
		Template: templates.UpdateKKHostsScriptTmpl,
		Dst:      scriptPath,
		Data: util.Data{
			"Hosts": bootstraptpl.GenerateHosts(runtime, a.KubeConf),
		},
	}
	if err := tplAction.Execute(runtime); err != nil {
		return errors.Wrapf(err, "failed to generate update hosts script: %s", scriptPath)
	}
	if _, err := runtime.GetRunner().SudoCmd(fmt.Sprintf("chmod +x %s", scriptPath), false, false); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to chmod +x update hosts script")
	}

	if _, err := runtime.GetRunner().SudoCmd(scriptPath, false, true); err != nil {
		return errors.Wrap(errors.WithStack(err), "failed to run update hosts script")
	}
	return nil
}

type CheckTerminusStateInHost struct {
	common.KubeAction
}

func (a *CheckTerminusStateInHost) Execute(runtime connector.Runtime) error {
	si := runtime.GetSystemInfo()
	var kubectlCMD string
	var kubectlCMDDefaultArgs []string
	var err error
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if si.IsDarwin() {
		minikube, err := util.GetCommand(common.CommandMinikube)
		if err != nil {
			return errors.Wrap(err, "failed to get minikube command")
		}
		_, _, err = util.Exec(ctx, fmt.Sprintf("%s update-context -p %s", minikube, a.KubeConf.Arg.MinikubeProfile), false, true)
		if err != nil {
			fmt.Printf("failed to update minikube context to %s, is it up and running?", a.KubeConf.Arg.MinikubeProfile)
			os.Exit(1)
		}
		kubectlCMD, err = util.GetCommand(common.CommandKubectl)
		if err != nil {
			return errors.Wrap(errors.WithStack(err), "kubectl not found")
		}
	} else if si.IsWindows() {
		kubectlCMD = "cmd"
		kubectlCMDDefaultArgs = []string{"/C", "wsl", "-d", a.KubeConf.Arg.WSLDistribution, "-u", "root", common.CommandKubectl}
	}

	getTerminusArgs := []string{"get", "terminus"}

	getTerminusCMD := exec.CommandContext(ctx, kubectlCMD, append(kubectlCMDDefaultArgs, getTerminusArgs...)...)
	getTerminusCMD.WaitDelay = 3 * time.Second
	output, err := getTerminusCMD.CombinedOutput()
	if err != nil {
		logger.Debugf("failed to run command %v, ouput: %s, err: %s", getTerminusCMD, output, err)
		fmt.Println("failed to check the existence of terminus, is it installed and running?")
		os.Exit(1)
	}

	return nil
}

type DetectPublicIPAddress struct {
	common.KubeAction
}

func (p *DetectPublicIPAddress) Execute(runtime connector.Runtime) error {
	if util.IsOnAWSEC2() {
		logger.Info("on AWS EC2 instance, will try to check if a public IP address is bound")
		awsPublicIP, err := util.GetPublicIPFromAWSIMDS()
		if err != nil {
			return errors.Wrap(err, "failed to get public IP from AWS")
		}
		if awsPublicIP != nil {
			logger.Info("retrieved public IP addresses from IMDS")
			p.KubeConf.Arg.NetworkSettings.CloudProviderPublicIP = awsPublicIP
			return nil
		}
	}

	if util.IsOnTencentCVM() {
		logger.Info("on Tencent CVM instance, will try to check if a public IP address is bound")
		tencentPublicIP, err := util.GetPublicIPFromTencentIMDS()
		if err != nil {
			return errors.Wrap(err, "failed to get public IP from Tencent")
		}
		if tencentPublicIP != nil {
			logger.Info("retrieved public IP addresses from IMDS")
			p.KubeConf.Arg.NetworkSettings.CloudProviderPublicIP = tencentPublicIP
			return nil
		}
	}

	if util.IsOnAliyunECS() {
		logger.Info("on Aliyun ECS instance, will try to check if a public IP address is bound")
		aliyunPublicIP, err := util.GetPublicIPFromAliyunIMDS()
		if err != nil {
			return errors.Wrap(err, "failed to get public IP from Aliyun")
		}
		if aliyunPublicIP != nil {
			logger.Info("retrieved public IP addresses from IMDS")
			p.KubeConf.Arg.NetworkSettings.CloudProviderPublicIP = aliyunPublicIP
			return nil
		}
	}

	osPublicIPs, err := util.GetPublicIPsFromOS()
	if err != nil {
		return errors.Wrap(err, "failed to get public IPs from OS")
	}
	if len(osPublicIPs) > 0 {
		logger.Info("detected public IP addresses on local network interface")
		p.KubeConf.Arg.NetworkSettings.OSPublicIPs = osPublicIPs
		return nil
	}

	if p.KubeConf.Arg.NetworkSettings.EnableReverseProxy != nil {
		if !*p.KubeConf.Arg.NetworkSettings.EnableReverseProxy {
			return nil
		}
		externalIP := getMyExternalIPAddr()
		if externalIP == nil {
			return errors.New("this installation is explicitly specified to disable reverse proxy but no valid public IP can be found")
		}
		p.KubeConf.Arg.NetworkSettings.ExternalPublicIP = externalIP
	}

	return nil

}

// getMyExternalIPAddr get my network outgoing ip address
func getMyExternalIPAddr() net.IP {
	sites := map[string]string{
		"httpbin":    "https://httpbin.org/ip",
		"ifconfigme": "https://ifconfig.me/all.json",
		"externalip": "https://myexternalip.com/json",
		"joinolares": "https://myip.joinolares.cn/ip",
	}

	type httpBin struct {
		Origin string `json:"origin"`
	}

	type ifconfigMe struct {
		IPAddr     string `json:"ip_addr"`
		RemoteHost string `json:"remote_host,omitempty"`
		UserAgent  string `json:"user_agent,omitempty"`
		Port       int    `json:"port,omitempty"`
		Method     string `json:"method,omitempty"`
		Encoding   string `json:"encoding,omitempty"`
		Via        string `json:"via,omitempty"`
		Forwarded  string `json:"forwarded,omitempty"`
	}

	type externalIP struct {
		IP string `json:"ip"`
	}

	var unmarshalFuncs = map[string]func(v []byte) string{
		"httpbin": func(v []byte) string {
			var hb httpBin
			if err := json.Unmarshal(v, &hb); err == nil && hb.Origin != "" {
				return hb.Origin
			}
			return ""
		},
		"ifconfigme": func(v []byte) string {
			var ifMe ifconfigMe
			if err := json.Unmarshal(v, &ifMe); err == nil && ifMe.IPAddr != "" {
				return ifMe.IPAddr
			}
			return ""
		},
		"externalip": func(v []byte) string {
			var extip externalIP
			if err := json.Unmarshal(v, &extip); err == nil && extip.IP != "" {
				return extip.IP
			}
			return ""
		},
		"joinolares": func(v []byte) string {
			return strings.TrimSpace(string(v))
		},
	}

	var mu sync.Mutex
	ch := make(chan any, len(sites))
	chSyncOp := func(f func()) {
		mu.Lock()
		defer mu.Unlock()
		if ch != nil {
			f()
		}
	}

	for site := range sites {
		go func(name string) {
			http.DefaultTransport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
			c := http.Client{Timeout: 5 * time.Second}
			resp, err := c.Get(sites[name])
			if err != nil {
				chSyncOp(func() { ch <- err })
				return
			}
			defer resp.Body.Close()
			respBytes, err := ioutil.ReadAll(resp.Body)
			if err != nil {
				chSyncOp(func() { ch <- err })
				return
			}

			ip := unmarshalFuncs[name](respBytes)
			//println(name, site, ip)
			chSyncOp(func() { ch <- ip })

		}(site)
	}

	tr := time.NewTimer(time.Duration(15*len(sites)+3) * time.Second)
	defer func() {
		tr.Stop()
		chSyncOp(func() {
			close(ch)
			ch = nil
		})
	}()

LOOP:
	for i := 0; i < len(sites); i++ {
		select {
		case r, ok := <-ch:
			if !ok {
				continue
			}

			switch v := r.(type) {
			case string:
				ip := net.ParseIP(v).To4()
				if ip.IsGlobalUnicast() && !ip.IsPrivate() {
					return ip
				}
			case error:
				logger.Debugf("got an error when reflecting public IP %v", v)
			}
		case <-tr.C:
			tr.Stop()
			logger.Debugf("timed out while fetching public IP")
			break LOOP
		}
	}

	return nil
}

type GetMasterInfo struct {
	common.KubeAction
	Print bool
	// Out, when non-nil, receives a copy of the probed info for callers outside
	// the pipeline (the pipeline cache does not outlive the run).
	Out *MasterInfo
}

type MasterInfo struct {
	JuiceFSEnabled      bool
	KubernetesInstalled bool
	OlaresInstalled     bool
	KubernetesType      string
	OlaresVersion       string
	MasterNodeName      string
	AllNodes            []string
	// CDNService is the cluster's OLARES_SYSTEM_CDN_SERVICE setting. It is
	// region-specific and only known to the cluster, so a joining worker adopts
	// the master's value instead of falling back to the compiled-in default.
	CDNService string
}

// clusterCDNServiceCmd prints the effective value of the cluster's
// OLARES_SYSTEM_CDN_SERVICE system environment variable, or nothing at all when
// the cluster is too old to declare it. go-template is used over jsonpath to
// keep the command free of double quotes, which survive neither the sudo
// wrapper nor the SSH shell unscathed.
const clusterCDNServiceCmd = "kubectl get systemenvs olares-system-cdn-service " +
	"-o go-template='{{if .value}}{{.value}}{{else}}{{.default}}{{end}}' 2>/dev/null || true"

func (t *GetMasterInfo) Execute(runtime connector.Runtime) (err error) {
	masterInfo := &MasterInfo{}
	defer func() {
		if err != nil {
			return
		}
		if t.Print {
			logger.Infof("Got master info:\nMasterHost: %s\nOlaresVersion: %s\nJuiceFSEnabled: %t\nKubernetesType: %s\nMasterNodeName: %s\nAllNodes: %s\nCDNService: %s\n",
				t.KubeConf.Arg.MasterHost, masterInfo.OlaresVersion, masterInfo.JuiceFSEnabled, masterInfo.KubernetesType, masterInfo.MasterNodeName, strings.Join(masterInfo.AllNodes, ","), masterInfo.CDNService)
		}

		if t.Out != nil {
			*t.Out = *masterInfo
		}
		t.PipelineCache.Set(common.MasterInfo, masterInfo)
	}()
	exist, err := runtime.GetRunner().FileExist(storage.JuiceFsServiceFile)
	if err != nil {
		return errors.Wrap(err, "failed to check whether JuiceFS service exists")
	}
	if !exist {
		masterInfo.JuiceFSEnabled = false
	} else {
		juiceFSCheckCMD := fmt.Sprintf("%s info %s", storage.JuiceFsFile, storage.OlaresJuiceFSRootDir)
		output, err := runtime.GetRunner().SudoCmd(juiceFSCheckCMD, false, false)
		if err != nil {
			return errors.Wrap(err, "failed to check JuiceFS status")
		}
		if !strings.Contains(output, "ERROR") {
			masterInfo.JuiceFSEnabled = true
		}
	}
	exists, err := runtime.GetRunner().FileExist("/usr/local/bin/kubectl")
	if err != nil {
		return errors.Wrap(err, "failed to check whether kubectl exists")
	}
	if !exists {
		masterInfo.KubernetesInstalled = false
		return nil
	}
	masterInfo.KubernetesInstalled = true
	nodeList := &corev1.NodeList{}
	nodeCheckCMD := "kubectl get node -o json 2>/dev/null"
	output, err := runtime.GetRunner().SudoCmd(nodeCheckCMD, false, false)
	if err != nil {
		return errors.Wrap(err, "failed to get Kubernetes node info")
	}
	masterInfo.KubernetesInstalled = true
	if err := json.Unmarshal([]byte(output), nodeList); err != nil {
		return errors.Wrap(err, "failed to parse Kubernetes node info")
	}
	for _, node := range nodeList.Items {
		masterInfo.AllNodes = append(masterInfo.AllNodes, node.Name)
		if _, ok := node.Labels["node-role.kubernetes.io/master"]; ok {
			masterInfo.MasterNodeName = node.Name
			if strings.Contains(node.Status.NodeInfo.KubeletVersion, common.K3s) {
				masterInfo.KubernetesType = common.K3s
			} else {
				masterInfo.KubernetesType = common.K8s
			}
		}
	}
	runtime.RemoteHost().SetName(masterInfo.MasterNodeName)
	t.KubeConf.Arg.MasterNodeName = masterInfo.MasterNodeName
	t.KubeConf.Arg.SetKubeVersion(masterInfo.KubernetesType)
	olaresVersionCMD := "kubectl get terminus -o jsonpath='{.items[*].spec.version}'"
	output, err = runtime.GetRunner().SudoCmd(olaresVersionCMD, false, false)
	if err != nil {
		if strings.Contains(err.Error(), "the server doesn't have a resource type") {
			masterInfo.OlaresInstalled = false
			return nil
		}
		return errors.Wrap(err, "failed to get Olares version (is it installed?)")
	}
	masterInfo.OlaresInstalled = true
	masterInfo.OlaresVersion = strings.TrimSpace(output)

	output, err = runtime.GetRunner().SudoCmd(clusterCDNServiceCmd, false, false)
	if err != nil {
		// The CDN endpoint is an optimization, not a requirement: a worker that
		// cannot learn it falls back to its own configuration.
		logger.Warnf("failed to read the cluster's CDN endpoint from the master, "+
			"the worker will use its own setting: %v", err)
	} else {
		masterInfo.CDNService = strings.TrimRight(strings.TrimSpace(output), "/")
	}
	return nil
}

type AddNodePrecheck struct {
	common.KubeAction
	// Bootstrapping marks the run at the very start of `node join`, before this
	// machine has been brought into a joinable shape. See CheckJoinEligibility.
	Bootstrapping bool
}

func (a *AddNodePrecheck) Execute(runtime connector.Runtime) error {
	v, ok := a.PipelineCache.Get(common.MasterInfo)
	if !ok {
		return errors.New("failed to get master info")
	}
	return CheckJoinEligibility(
		v.(*MasterInfo),
		a.KubeConf.Arg.OlaresVersion,
		runtime.GetSystemInfo().GetHostname(),
		a.KubeConf.Arg.OlaresCDNService,
		a.Bootstrapping,
	)
}

// CheckJoinEligibility reports every reason this worker cannot join the cluster
// described by masterInfo, as a single aggregated error so the operator sees all
// of them at once instead of fixing them one round trip at a time.
//
// This is the one definition of join policy. It runs twice per join: once at the
// start, to fail before anything is downloaded, and again inside the add-node
// pipeline once the node has been brought into shape.
//
// bootstrapping selects the first of those two runs, where the node name is not
// checked yet because the join flow is about to rename this machine if it
// collides.
func CheckJoinEligibility(masterInfo *MasterInfo, workerVersion, workerHostname, cdnService string, bootstrapping bool) error {
	var errs []string
	if !masterInfo.JuiceFSEnabled {
		errs = append(errs, "[JuiceFS] the master node has not enabled JuiceFS, which is required for multi nodes "+
			"to share a same view of FileSystem\n"+
			"          run 'sudo olares-cli node enable-juicefs' on the master first")
	}
	if !masterInfo.KubernetesInstalled {
		errs = append(errs, "[Kubernetes] the master node has not installed Kubernetes")
	}
	if !masterInfo.OlaresInstalled {
		errs = append(errs, "[Olares] the master node has not installed Olares")
	}
	if masterInfo.OlaresInstalled && masterInfo.OlaresVersion != "" && workerVersion != "" &&
		masterInfo.OlaresVersion != workerVersion {
		// Matching versions means matching olares-cli binaries, which only the
		// bootstrap script can arrange, so the remedy is to (re)run the command
		// the master generates rather than to fix anything up by hand.
		errs = append(errs, fmt.Sprintf(
			"[Version] the master node is running Olares %s, but this node's installer is %s\n"+
				"          to join the cluster, this node must use the same version as the master\n"+
				"          regenerate the join command on the master with 'sudo olares-cli node join-command'\n"+
				"          and run it on this node",
			masterInfo.OlaresVersion, workerVersion))
	}
	if !bootstrapping {
		for _, node := range masterInfo.AllNodes {
			if strings.EqualFold(node, workerHostname) {
				errs = append(errs, fmt.Sprintf(
					"[NodeName] the node name: %q has already been occupied by another node", node))
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf(
			"precheck failed, unable to add current node to the cluster:\n%s",
			strings.Join(errs, "\n"))
	}
	return nil
}

type SaveMasterHostConfig struct {
	common.KubeAction
}

func (a *SaveMasterHostConfig) Execute(runtime connector.Runtime) error {
	if a.KubeConf.Arg.MasterHost == "" {
		logger.Info("master host is empty, skip saving to master config")
		return nil
	}
	content, err := json.MarshalIndent(a.KubeConf.Arg.MasterHostConfig, "", "    ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(runtime.GetBaseDir(), common.MasterHostConfigFile), content, 0600)
}

type WaitTimeSyncTask struct {
	common.KubeAction
}

func (t *WaitTimeSyncTask) Execute(runtime connector.Runtime) error {
	if chronyc, err := util.GetCommand(common.CommandChronyc); err == nil && chronyc != "" {
		ticker := time.NewTicker(2 * time.Second)
		timeout := time.NewTimer(5 * time.Minute)
		defer ticker.Stop()
		defer timeout.Stop()
		for {
			select {
			case <-ticker.C:
				// output format:
				// 68839BAF,104.131.155.175,3,1772592384.619310832,-0.001840593,0.001674238,0.001874871,-5.194,-0.001,0.112,0.162520304,0.010412607,1035.0,Normal
				if res, err := runtime.GetRunner().Cmd(fmt.Sprintf("%s -c tracking", chronyc), false, true); err != nil {
					logger.Errorf("failed to execute chronyc tracking: %v", err)
					return err
				} else {
					resToken := strings.Split(res, ",")
					// if the stratum of the server is 10 which means the local reference (hardware RTC) is active.
					if strings.ToLower(resToken[2]) != "10" { // Stratum
						logger.Infof("time synchronization is normal")
						return nil
					}
				}
			case <-timeout.C:
				return fmt.Errorf("timeout waiting for time synchronization")
			}
		}
	}
	return nil
}
