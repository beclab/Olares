package terminus

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/action"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/manifest"
	"github.com/beclab/Olares/cli/pkg/terminus/templates"
	"github.com/pkg/errors"
)

const inputBrokerBinaryID = "olares-input-broker"

func InputBrokerTask() task.Interface {
	return &task.LocalTask{Name: "InstallInputBroker", Action: new(ReconcileInputBroker), Retry: 3, Delay: 5 * time.Second, Timeout: 2 * time.Minute}
}

type InstallInputBrokerModule struct {
	common.KubeModule
	manifest.ManifestModule
}

func (m *InstallInputBrokerModule) Init() {
	m.Name = "InstallInputBroker"
	m.Tasks = []task.Interface{&task.RemoteTask{
		Name: "InstallInputBroker", Action: &ReconcileInputBroker{Manifest: m.Manifest, BaseDir: m.BaseDir},
		Hosts: m.Runtime.GetHostsByRole(common.K8s), Parallel: false, Retry: 3, Delay: 5 * time.Second, Timeout: 2 * time.Minute,
	}}
}

type ReconcileInputBroker struct {
	common.KubeAction
	Manifest manifest.InstallationManifest
	BaseDir  string
}

func (a *ReconcileInputBroker) Execute(runtime connector.Runtime) error {
	items := a.Manifest
	if items == nil {
		var err error
		items, err = manifest.FromCache(a.PipelineCache)
		if err != nil {
			return err
		}
	}
	item, err := items.Get(inputBrokerBinaryID)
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
		return errors.Wrap(err, "sync input broker archive failed")
	}
	install := fmt.Sprintf("mkdir -p %q && tar -xzf %q -C %q %s && (systemctl stop olares-input-broker 2>/dev/null || true) && install -m 0755 %q /usr/local/bin/%s",
		common.TmpDir, archive, common.TmpDir, inputBrokerBinaryID, filepath.Join(common.TmpDir, inputBrokerBinaryID), inputBrokerBinaryID)
	if _, err := runtime.GetRunner().SudoCmd(install, false, false); err != nil {
		return errors.Wrap(err, "install input broker binary failed")
	}
	service := action.Template{Name: "InputBrokerService", Template: templates.InputBrokerService, Dst: filepath.Join("/etc/systemd/system", templates.InputBrokerService.Name()), PrintContent: true}
	service.Init(a.ModuleCache, a.PipelineCache)
	if err := service.Execute(runtime); err != nil {
		return err
	}
	if _, err := runtime.GetRunner().SudoCmd("systemctl daemon-reload && systemctl enable olares-input-broker && systemctl restart olares-input-broker", false, true); err != nil {
		return errors.Wrap(err, "enable input broker service failed")
	}
	return nil
}
