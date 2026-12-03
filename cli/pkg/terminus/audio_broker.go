package terminus

import (
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/action"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/core/util"
	"github.com/beclab/Olares/cli/pkg/manifest"
	"github.com/beclab/Olares/cli/pkg/terminus/templates"
	"github.com/pkg/errors"
)

const audioBrokerBinaryID = "olares-audio-broker"

// AudioBrokerTask returns the per-node upgrade task. The same reconcile action
// is also used by InstallAudioBrokerModule for every node during installation.
func AudioBrokerTask() task.Interface {
	return &task.LocalTask{
		Name:    "InstallAudioBroker",
		Action:  new(ReconcileAudioBroker),
		Retry:   3,
		Delay:   5 * time.Second,
		Timeout: 2 * time.Minute,
	}
}

// InstallAudioBrokerModule installs the host service on every Kubernetes node.
type InstallAudioBrokerModule struct {
	common.KubeModule
	manifest.ManifestModule
}

func (m *InstallAudioBrokerModule) Init() {
	m.Name = "InstallAudioBroker"
	m.Tasks = []task.Interface{&task.RemoteTask{
		Name:     "InstallAudioBroker",
		Action:   &ReconcileAudioBroker{Manifest: m.Manifest, BaseDir: m.BaseDir},
		Hosts:    m.Runtime.GetHostsByRole(common.K8s),
		Parallel: false,
		Retry:    3,
		Delay:    5 * time.Second,
		Timeout:  2 * time.Minute,
	}}
}

// ReconcileAudioBroker installs the release binary and an idempotent systemd
// unit that runs in the host desktop audio user's session.
type ReconcileAudioBroker struct {
	common.KubeAction
	Manifest manifest.InstallationManifest
	BaseDir  string
}

func (a *ReconcileAudioBroker) Execute(runtime connector.Runtime) error {
	items := a.Manifest
	if items == nil {
		var err error
		items, err = manifest.FromCache(a.PipelineCache)
		if err != nil {
			return err
		}
	}
	item, err := items.Get(audioBrokerBinaryID)
	if err != nil {
		return err
	}
	baseDir := a.BaseDir
	if baseDir == "" {
		baseDir = runtime.GetBaseDir()
	}
	source := item.FilePath(baseDir)
	archive := filepath.Join(common.TmpDir, item.Filename)
	if err := runtime.GetRunner().Scp(source, archive); err != nil {
		return errors.Wrap(err, "sync audio broker archive failed")
	}
	install := fmt.Sprintf("mkdir -p %q && tar -xzf %q -C %q %s && (systemctl stop olares-audio-broker 2>/dev/null || true) && install -m 0755 %q /usr/local/bin/%s",
		common.TmpDir, archive, common.TmpDir, audioBrokerBinaryID,
		filepath.Join(common.TmpDir, audioBrokerBinaryID), audioBrokerBinaryID)
	if _, err := runtime.GetRunner().SudoCmd(install, false, false); err != nil {
		return errors.Wrap(err, "install audio broker binary failed")
	}

	user, uid, err := audioRuntimeIdentity(runtime)
	if err != nil {
		return err
	}
	authorizationURL := audioBrokerAuthorizationURL(runtime)
	service := action.Template{
		Name:         "AudioBrokerService",
		Template:     templates.AudioBrokerService,
		Dst:          filepath.Join("/etc/systemd/system", templates.AudioBrokerService.Name()),
		Data:         util.Data{"User": user, "UID": uid, "AuthorizationURL": authorizationURL},
		PrintContent: true,
	}
	service.Init(a.ModuleCache, a.PipelineCache)
	if err := service.Execute(runtime); err != nil {
		return err
	}
	if _, err := runtime.GetRunner().SudoCmd("systemctl daemon-reload && systemctl enable olares-audio-broker && systemctl restart olares-audio-broker", false, true); err != nil {
		return errors.Wrap(err, "enable audio broker service failed")
	}
	return nil
}

func audioBrokerAuthorizationURL(runtime connector.Runtime) string {
	const fallback = "http://app-service.os-framework.svc:6755/app-service/internal/v1/bluetooth/audio-authorizations"
	command := `ip=$(getent ahostsv4 app-service.os-framework.svc 2>/dev/null | awk 'NR==1 {print $1}')
if [ -z "$ip" ]; then
  for config in /etc/rancher/k3s/k3s.yaml /etc/kubernetes/admin.conf; do
    [ -r "$config" ] || continue
    ip=$(KUBECONFIG="$config" kubectl -n os-framework get service app-service -o jsonpath='{.spec.clusterIP}' 2>/dev/null) && [ -n "$ip" ] && break
  done
fi
printf '%s' "$ip"`
	output, err := runtime.GetRunner().SudoCmd(command, false, false)
	ip := strings.TrimSpace(output)
	if err != nil || net.ParseIP(ip) == nil {
		return fallback
	}
	return "http://" + net.JoinHostPort(ip, "6755") + "/app-service/internal/v1/bluetooth/audio-authorizations"
}

func audioRuntimeIdentity(runtime connector.Runtime) (string, uint64, error) {
	fallback := ""
	if host := runtime.RemoteHost(); host != nil {
		fallback = host.GetUser()
	}
	command := fmt.Sprintf(`for socket in /run/user/*/pulse/native /run/user/*/pipewire-0; do
  [ -S "$socket" ] || continue
  uid=$(stat -c %%u "$socket")
  user=$(getent passwd "$uid" | cut -d: -f1)
  if [ -n "$user" ] && [ "$user" != root ]; then printf '%%s %%s' "$user" "$uid"; exit 0; fi
done
user=%q
if [ -z "$user" ] || [ "$user" = root ] || ! id "$user" >/dev/null 2>&1; then
  user=$(getent passwd | awk -F: '$3 >= 1000 && $3 < 60000 && $7 !~ /(nologin|false)$/ { print $1; exit }')
fi
[ -n "$user" ] || exit 1
printf '%%s %%s' "$user" "$(id -u "$user")"`, fallback)
	output, err := runtime.GetRunner().SudoCmd(command, false, false)
	if err != nil {
		return "", 0, errors.Wrap(err, "find host audio user failed")
	}
	fields := strings.Fields(output)
	if len(fields) != 2 || fields[0] == "root" {
		return "", 0, fmt.Errorf("invalid host audio identity %q", output)
	}
	uid, err := strconv.ParseUint(fields[1], 10, 32)
	if err != nil || uid == 0 {
		return "", 0, fmt.Errorf("invalid host audio uid %q", fields[1])
	}
	return fields[0], uid, nil
}
