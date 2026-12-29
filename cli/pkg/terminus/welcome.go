package terminus

import (
	"fmt"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/logger"
	"github.com/beclab/Olares/cli/pkg/core/task"
)

type WelcomeMessage struct {
	common.KubeAction
}

func (t *WelcomeMessage) Execute(runtime connector.Runtime) error {
	port := 30180
	localIP := runtime.GetSystemInfo().GetLocalIp()
	logger.InfoInstallationProgress("Installation wizard is complete")
	logger.InfoInstallationProgress("All done")
	fmt.Printf("\n\n\n\n------------------------------------------------\n\n")
	if rollout, err := RequireTrafficRollout(t.PipelineCache); err == nil && rollout.WizardHostOnly() {
		logger.Info("Wizard access is limited to this node. Use an SSH tunnel for remote activation.")
	}
	logger.Info("Olares is running locally at:")
	logger.Infof("http://%s:%d", localIP, port)
	fmt.Println()
	logger.Info("Open your browser and visit the above address")
	logger.Info("with the following credentials:")
	fmt.Println()
	logger.Infof("Username: %s", t.KubeConf.Arg.User.UserName)
	// Only to the terminal: the log is what people send to others.
	fmt.Printf("Password: %s\n", t.KubeConf.Arg.User.Password)
	fmt.Printf("\n------------------------------------------------\n\n\n\n\n")
	fmt.Println()

	// If AMD GPU on Ubuntu 22.04/24.04, print warning about reboot for ROCm
	if si := runtime.GetSystemInfo(); si.IsUbuntu() && (si.IsUbuntuVersionEqual(connector.Ubuntu2204) || si.IsUbuntuVersionEqual(connector.Ubuntu2404)) {
		if si.IsRyzenAIMax() || si.IsAmdGPU() {
			logger.Warnf("\x1b[31mWarning: To enable ROCm, please reboot your machine after activation.\x1b[0m")
			fmt.Println()
		}
	}

	return nil
}

type WelcomeModule struct {
	common.KubeModule
}

func (m *WelcomeModule) Init() {
	logger.InfoInstallationProgress("Starting Olares ...")
	m.Name = "Welcome"

	waitServicesReady := &task.LocalTask{
		Name:   "WaitServicesReady",
		Action: new(CheckSystemComponentsReady),
		Retry:  60,
		Delay:  15 * time.Second,
	}

	welcomeMessage := &task.LocalTask{
		Name:   "WelcomeMessage",
		Action: new(WelcomeMessage),
	}

	mark := &task.LocalTask{Name: "EnsureMasterCalicoMark", Action: new(EnsureMasterCalicoMark)}
	m.Tasks = append(m.Tasks, waitServicesReady, mark, welcomeMessage)
}
