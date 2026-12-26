package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	clistate "github.com/beclab/Olares/cli/pkg/daemon/state"
	"github.com/beclab/Olares/daemon/internel/watcher"
	"github.com/beclab/Olares/daemon/pkg/commands"
	"github.com/beclab/Olares/daemon/pkg/nets"
	"github.com/beclab/Olares/daemon/pkg/utils"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	"k8s.io/utils/pointer"

	"github.com/pbnjay/memory"
)

// state is a daemon-local alias of the canonical wire-format struct
// defined in cli/pkg/daemon/state. Keeping it as an alias means
// existing daemon code keeps using the same field names without
// changes, while the CLI shares the exact same data type.
type state = clistate.State

var CurrentState state
var StateTrigger chan struct{}
var TerminusStateMu sync.Mutex

func init() {
	CurrentState.TerminusState = Checking
	CurrentState.TerminusdState = Initialize
	StateTrigger = make(chan struct{})

	// Readers have something to read before the first refresh, and it says so:
	// nothing has been observed yet.
	publishObservation(false, time.Time{})
}

// ChangeTerminusStateTo updates the global TerminusState under the
// shared mutex. It used to be a method on state, but methods cannot
// be defined on a type alias whose underlying type lives in another
// package, so it is now a package-level function.
func ChangeTerminusStateTo(s TerminusState) {
	TerminusStateMu.Lock()
	defer TerminusStateMu.Unlock()

	CurrentState.TerminusState = s
	// A transition a command asked for, not something that was observed, so
	// readers see it immediately while the observation time stays put.
	publishLocked(false, time.Time{})
}

// InstallationFailed records that the installation ended without finishing,
// unless it was stopped in order to uninstall.
func InstallationFailed() {
	TerminusStateMu.Lock()
	defer TerminusStateMu.Unlock()

	if isUninstalling() {
		return
	}
	CurrentState.InstallingState = Failed
	CurrentState.TerminusState = InstallFailed
	if !commands.FailedInstallMarked() {
		if err := commands.MarkFailedInstall(); err != nil {
			klog.Error("remember the failed installation, ", err)
		}
	}
	publishLocked(false, time.Time{})
}

// forgetFailedRemoval is for when Olares turns out to run. A removal that failed
// would otherwise explain every later error, and let the display remove Olares
// without the signature of its owner. The caller holds TerminusStateMu.
func forgetFailedRemoval() {
	if CurrentState.UninstallingState == Failed {
		CurrentState.UninstallingState = ""
		CurrentState.UninstallingProgress = ""
		CurrentState.UninstallingProgressNum = 0
		commands.ClearRemovalMark()
	}
}

// recallFailedRemoval is for the first look after olaresd started. A removal
// that was under way or had failed by then left Olares in pieces, and trying
// again is the only way out. The caller holds TerminusStateMu.
func recallFailedRemoval() {
	if CurrentState.UninstallingState == "" && commands.RemovalMarked() {
		CurrentState.UninstallingState = Failed
	}
}

// lookAtInstallation finds out whether Olares is being installed, is installed,
// or is there in part because installing it failed, which InstallingState then
// says. It needs no network. The caller holds TerminusStateMu.
func lookAtInstallation() (installing, installed bool, err error) {
	installing, err = IsTerminusInstalling()
	stopped := err == ErrInstallFailed
	if err != nil && !stopped || installing {
		return installing, false, err
	}
	if installed, err = IsTerminusInstalled(); err != nil {
		return false, false, err
	}
	if stopped && !installed && !commands.FailedInstallMarked() {
		// Known from the pid file alone, which a removal takes away first.
		if err := commands.MarkFailedInstall(); err != nil {
			klog.Error("remember the failed installation, ", err)
		}
	}
	if !installed && (stopped || commands.FailedInstallMarked()) {
		// Somebody tries again by hand. From here on it is an installation like
		// any other: it can hang, fail, and be stopped at the display.
		if pid, found := commands.InstallByHand(); found {
			if err := errors.Join(commands.MarkFailedInstall(), os.WriteFile(commands.INSTALLING_PID_FILE, []byte(strconv.Itoa(int(pid))), 0o644)); err != nil {
				return false, false, err
			}
			CurrentState.InstallingState = ""
			CurrentState.InstallingProgress = ""
			CurrentState.InstallingProgressNum = 0
			return true, false, nil
		}
	}

	if !installed && !commands.RemovedSinceMark() {
		if stopped || commands.FailedInstallMarked() {
			CurrentState.InstallingState = Failed
		}
		return false, false, nil
	}
	// Somebody finished the installation, or cleared it away.
	commands.ClearFailedInstallMark()
	if stopped {
		if err := os.Remove(commands.INSTALLING_PID_FILE); err != nil && !os.IsNotExist(err) {
			klog.Error("forget the failed installation, ", err)
		}
	}
	if CurrentState.InstallingState == Failed {
		CurrentState.InstallingState = ""
		CurrentState.InstallingProgress = ""
		CurrentState.InstallingProgressNum = 0
	}
	return false, installed, nil
}

// Unfinished says whether all there is to remove is an installation that did
// not get to its end, or what a removal left. Nobody's files are in there. It
// goes by what is on this machine, so that it holds without a network.
func Unfinished(st *clistate.State) bool {
	if st.UninstallingState == Failed {
		return true
	}
	if installed, err := IsTerminusInstalled(); err != nil || installed {
		return false
	}
	_, running := commands.RunningCLI(commands.INSTALLING_PID_FILE, "install")
	return running || st.InstallingState == Failed
}

// k3sUnit is gone once a removal got as far as Kubernetes.
var k3sUnit = "/etc/systemd/system/k3s.service"

// IsWorker says whether this machine is a worker node. A daemon that started
// while the control plane was away has not been told its role yet, so it goes by
// how k3s is run here then. What neither tells is not a worker.
func IsWorker(st *clistate.State) bool {
	if st.NodeRole != "" {
		return st.NodeRole == "worker"
	}
	unit, err := os.ReadFile(k3sUnit)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(unit), "\n") {
		if strings.TrimSpace(line) == `Environment="K3S_ROLE=agent"` {
			return true
		}
	}
	return false
}

// beyondStarting says whether waiting for this machine to start is in vain:
// too little is left of Olares after a removal that failed. The caller holds
// TerminusStateMu.
func beyondStarting() bool {
	if CurrentState.UninstallingState != Failed {
		return false
	}
	if installed, err := IsTerminusInstalled(); err != nil || !installed {
		return err == nil
	}
	_, err := os.Stat(k3sUnit)
	return os.IsNotExist(err)
}

// Removed is for when a removal got to its end.
func Removed() {
	TerminusStateMu.Lock()
	defer TerminusStateMu.Unlock()

	commands.ClearRemovalMark()
	commands.ClearFailedInstallMark()
	CurrentState.InstallingState = ""
	CurrentState.InstallingProgress = ""
	CurrentState.InstallingProgressNum = 0
	CurrentState.UninstallingState = Completed
	CurrentState.UninstallingProgress = "100%"
	CurrentState.UninstallingProgressNum = 100
	CurrentState.TerminusState = NotInstalled
	publishLocked(false, time.Time{})
}

func isUninstalling() bool {
	_, running := commands.RunningCLI(commands.UNINSTALLING_PID_FILE, "uninstall")
	return running
}

func bToGb(b uint64) string {
	return fmt.Sprintf("%d G", b/1024/1024/1024)
}

func primaryGPU(gpuList []string) *string {
	if len(gpuList) == 0 {
		return nil
	}
	return pointer.String(gpuList[0])
}

// CheckCurrentStatus refreshes the state and publishes the result.
//
// The refresh itself holds TerminusStateMu throughout, so the publish happens
// after it, on the caller's goroutine: a reader must never end up waiting on
// the probes this makes.
func CheckCurrentStatus(ctx context.Context) error {
	err := refreshCurrentStatus(ctx)
	// An error means the refresh stopped somewhere in the middle, leaving most
	// of the state as the previous round left it. Publishing it without moving
	// the observation time is how that stays visible.
	publishObservation(err == nil, time.Now())
	return err
}

func refreshCurrentStatus(ctx context.Context) error {
	TerminusStateMu.Lock()
	name, err := utils.GetOlaresNameFromReleaseFile()
	if err != nil {
		klog.Error("get olares name from release file error, ", err)
	} else if name != "" {
		// Only when the file actually names one. A node that joined an
		// existing cluster has no OLARES_NAME — that file is written where the
		// activation happened — and assigning the empty string here would
		// erase the ID resolved from the cluster below on every pass.
		CurrentState.TerminusName = &name
	}

	var currentTerminusState TerminusState = CurrentState.TerminusState
	defer func() {
		if currentTerminusState == SystemError && !beyondStarting() {
			restarting, err := utils.SystemStartLessThan(10 * time.Minute) // uptime less then 10 minutes
			if err != nil {
				klog.Error(err)
			}

			if restarting {
				currentTerminusState = Restarting
			}
		}

		CurrentState.TerminusState = currentTerminusState
		TerminusStateMu.Unlock()
		klog.Info("current state: ", CurrentState.TerminusState)
	}()

	// Deprecated, only for Olares Zero
	// utils.ForceMountHdd(ctx)

	// set default value
	if CurrentState.TerminusVersion == nil {
		CurrentState.TerminusVersion = &commands.INSTALLED_VERSION
	}
	CurrentState.DefaultFRPServer = os.Getenv("FRP_SERVER")
	CurrentState.FRPEnable = os.Getenv("FRP_ENABLE")
	container := os.Getenv("CONTAINER_MODE")
	if container != "" {
		CurrentState.ContainerMode = pointer.String(container)
	}

	// get machine info
	osType, osInfo, osArch, osVersion, osKernel, err := GetMachineInfo(ctx)
	if err != nil {
		klog.Error("get machine info from terminus cli error, ", err)
	}

	diskSize, err := utils.GetNodeFilesystemTotalSize()
	if err != nil {
		klog.Error("get node filesystem total size error, ", err)
	}

	gpuList, err := utils.GetGpuInfo()
	if err != nil {
		klog.Error("get gpu info error, ", err)
	}
	if gpuList == nil {
		gpuList = []string{}
	}

	hostname, err := os.Hostname()
	if err != nil {
		klog.Error("get hostname error, ", err)
	}

	CurrentState.OsArch = osArch
	CurrentState.OsKernel = osKernel
	CurrentState.OsInfo = osInfo
	CurrentState.OsVersion = osVersion
	CurrentState.OsType = osType
	CurrentState.DeviceName = utils.GetDeviceName()
	CurrentState.CpuInfo = utils.GetCPUName()
	CurrentState.Memory = bToGb(memory.TotalMemory())
	CurrentState.Disk = bToGb(diskSize)
	CurrentState.GPUList = gpuList
	CurrentState.GpuInfo = primaryGPU(gpuList)
	CurrentState.HostName = &hostname

	// get network info
	ips, err := nets.GetInternalIpv4Addr()
	if err != nil {
		// What failed before is known without a network, and so is the way out.
		currentTerminusState = NetworkNotReady
		if isUninstalling() {
			currentTerminusState = Uninstalling
			return err
		}
		recallFailedRemoval()
		if _, _, err := lookAtInstallation(); err != nil {
			klog.Error("look at the installation, ", err)
		}
		return err
	}

	// Use a single lightweight enumeration that also switches unmanaged
	// devices to managed. CheckCurrentStatus only reads Name/Type/Connection
	// below, so the expensive per-device detail queries are intentionally
	// skipped here to avoid hammering NetworkManager on this 5s poll.
	devices, err := utils.ManagedDeviceStatus(ctx)
	if err != nil {
		klog.Error("managed device status error, ", err)
	}

	// clear value
	CurrentState.WifiConnected = false
	CurrentState.WifiSSID = nil
	CurrentState.WiredConnected = false
	for _, i := range ips {
		if devices != nil {
			if d, ok := devices[i.Iface.Name]; ok {
				switch d.Type {
				case "wifi":
					CurrentState.WifiConnected = true
					CurrentState.WifiSSID = &d.Connection
				case "ethernet":
					CurrentState.WiredConnected = true
				}
				continue
			}
		}

		// for macos
		if strings.HasPrefix(i.Iface.Name, "wl") {
			CurrentState.WifiConnected = true
			CurrentState.WifiSSID = utils.WifiName()
		}

		if strings.HasPrefix(i.Iface.Name, "en") || strings.HasPrefix(i.Iface.Name, "eth") {
			CurrentState.WiredConnected = true
		}

	}

	hostIp, err := nets.GetHostIp()
	if err != nil {
		return err
	}

	fix := func() error {
		if len(ips) > 0 {
			hostIp = ips[0].IP
			err = nets.FixHostIP(hostIp)
			if err != nil {
				return err
			}
		} else {
			// no internal ip, clear host ip
			hostIp = ""
		}
		return nil
	}

	// GetHostIp reads the explicit hosts selection. A selected address that
	// still belongs to a local interface must not be replaced by resolver data.
	if hostIp != "" {
		if !slices.ContainsFunc(ips, func(i *nets.NetInterface) bool { return i.IP == hostIp }) {
			// wrong host ip
			klog.Warningf("host ip %s not in internal ips, try to fix it", hostIp)
			if err = fix(); err != nil {
				klog.Warning("fix host ip failed,", err)
			}
		} else if hostIpInFile, err := nets.GetHostIpFromHostsFile(hostname); err == nil && hostIpInFile == "" {
			klog.Warningf("host ip for %s is missing from hosts file, try to fix it", hostname)
			if err = fix(); err != nil {
				klog.Warning("fix host ip failed,", err)
			}
		}
	}

	if conflict, err := nets.ConflictDomainIpInHostsFile(hostname); err != nil {
		return err
	} else if conflict {
		klog.Warningf("domain %s conflict with internal ip, try to fix it", hostname)
		if err = fix(); err != nil {
			klog.Warning("fix host ip failed,", err)
		}
	}

	CurrentState.HostIP = hostIp
	if time.Since(CurrentState.ExternalIPProbeTime) > 1*time.Minute {
		CurrentState.ExternalIP = nets.GetMyExternalIPAddr()
		CurrentState.ExternalIPProbeTime = time.Now()
	}

	// get olares state

	if shutdown, err := IsSystemShuttingdown(); err != nil {
		return err
	} else if shutdown {
		// If this shutdown is the reboot triggered at the end of an upgrade
		// (olares-cli writes the reboot marker before flipping the
		// OlaresVersion CR to the target), keep reporting the system as
		// Upgrading rather than Shutdown, so the frontend keeps showing the
		// upgrade as in progress (about to reboot) instead of briefly
		// reporting it complete. Gating on the real shutdown signal here -
		// instead of on the marker alone - means a stale marker left behind by
		// a reboot that never happened cannot wedge the state in Upgrading.
		if _, statErr := os.Stat(UpgradeRebootMarkFile); statErr == nil {
			currentTerminusState = Upgrading
			return nil
		}
		currentTerminusState = Shutdown
		return nil
	}

	// Half removed, everything below would read as a system error, or as an
	// address to change in what is left. Nothing would come of either.
	if isUninstalling() {
		currentTerminusState = Uninstalling
		return nil
	}
	recallFailedRemoval()
	removalFailed := CurrentState.UninstallingState == Failed

	if CurrentState.TerminusState != IPChanging && !removalFailed {
		// if olaresd restarted, retain ip changing state
		if ipChanging, err := IsIpChangeRunning(); err != nil {
			if err == ErrChangeIpFailed {
				klog.Error("check state, change ip process failed")
				currentTerminusState = IPChangeFailed
				return nil
			}

			return err
		} else if ipChanging {
			klog.Warning("ip changing command is still running, state mismatch")
			return nil
		} else {
			// device reboot, ip change failed file still exists
			if _, err = os.Stat(commands.PREV_IP_CHANGE_FAILED); err == nil {
				// resume ip change failed state
				currentTerminusState = IPChangeFailed
				return nil
			} else if CurrentState.TerminusState == IPChanging {
				// ip changing not in process, however the current state is mismatch
				// set temporary state to checking
				currentTerminusState = Checking
			}
		}
	}

	// if ip changing in progress, waiting for it finished anyway
	if currentTerminusState == IPChanging {
		return nil
	}

	installing, installed, err := lookAtInstallation()
	if err != nil {
		return err
	} else if installing {
		currentTerminusState = Installing
		return nil
	}

	if !installed {
		if CurrentState.InstallingState == Failed {
			currentTerminusState = InstallFailed
			if removalFailed {
				// Clearing it away failed too, and is still to be done.
				currentTerminusState = SystemError
			}
			return nil
		}

		if k3srunning, err := IsK3SRunning(ctx); err != nil {
			return err
		} else if k3srunning {
			currentTerminusState = SystemError
			return nil
		}

		currentTerminusState = NotInstalled
		forgetFailedRemoval()
		CurrentState.InstallingProgress = ""
		CurrentState.InstallingState = ""
		CurrentState.InstalledTime = nil
		CurrentState.InitializedTime = nil
		CurrentState.ClusterUnreachable = false
		CurrentState.WizardStatus = ""
		CurrentState.NodeName = ""
		CurrentState.NodeRole = ""
		CurrentState.NodeCount = 0

	} else {
		currentTerminusState = Uninitialized
	}

	if !removalFailed && utils.IsIpChanged(ctx, CurrentState.TerminusState != NotInstalled) &&
		CurrentState.TerminusState != IPChanging {
		currentTerminusState = InvalidIpAddress
		return nil
	}

	if currentTerminusState == NotInstalled {
		return nil
	}

	kubeClient, err := utils.GetKubeClient()
	if err != nil {
		currentTerminusState = SystemError
		return err
	}
	dynamicClient, err := utils.GetDynamicClient()
	if err != nil {
		currentTerminusState = SystemError
		return err
	}

	// A node whose release file does not name the owner learns the Olares ID
	// from the cluster. It is resolved here rather than only once every system
	// component is ready, because a degraded cluster is exactly when an
	// operator reaches for a power command, and the routes that authorize one
	// have no other way to tell whose signature they are holding.
	if CurrentState.TerminusName == nil || *CurrentState.TerminusName == "" {
		if terminusName, err := utils.GetAdminUserTerminusName(ctx); err != nil {
			// Quiet: this runs on a 5s poll, and a cluster still coming up has
			// no user record for it to find yet.
			klog.V(4).Info("resolve the owner's olares name from the cluster, ", err)
		} else {
			klog.Info("resolved the owner's olares name from the cluster: ", terminusName)
			CurrentState.TerminusName = &terminusName
		}
	}

	refreshNodePlacement(ctx, kubeClient)

	pressure, err := utils.GetNodesPressure(ctx, kubeClient)
	if err != nil {
		klog.Error("get nodes pressure error, ", err)
		CurrentState.Pressure = nil
	} else {
		CurrentState.Pressure = refreshNodePressure(ctx, pressure)
	}

	if CurrentState.InstallFinishedTime != nil {
		CurrentState.InstalledTime = pointer.Int64(CurrentState.InstallFinishedTime.Unix())
	} else {
		CurrentState.InstalledTime, err = utils.GetTerminusInstalledTime(ctx, kubeClient)
		if err != nil {
			klog.Error(err)
		}
	}

	// only set system state to Upgrading if actual upgrade should be in progress
	// (not during download phase)
	upgradeTarget, err := GetOlaresUpgradeTarget()
	if err != nil {
		// keep the current state if error occurs when getting upgrade target, avoid state flapping
		currentTerminusState = CurrentState.TerminusState
		return fmt.Errorf("error getting Olares upgrade target: %v", err.Error())
	}
	if upgradeTarget != nil && upgradeTarget.Downloaded && !upgradeTarget.DownloadOnly {
		currentTerminusState = Upgrading
		return nil
	}

	// The checks below read caches, which keep answering after the API is gone.
	if err := utils.ReachCluster(ctx, kubeClient); err != nil {
		klog.Warning("reach the cluster api, ", err)
		if apiFailures++; apiFailures < apiFailureLimit {
			currentTerminusState = CurrentState.TerminusState
			return nil
		}
		currentTerminusState = SystemError
		CurrentState.ClusterUnreachable = true
		return nil
	}
	apiFailures = 0
	CurrentState.ClusterUnreachable = false

	if tmsrunning, err := utils.IsTerminusRunning(ctx, kubeClient); err != nil {
		currentTerminusState = SystemError
		return err
	} else if tmsrunning {
		currentTerminusState = Uninitialized

		terminusName, err := utils.GetAdminUserTerminusName(ctx)
		if err != nil {
			klog.Error("get user olares name error, ", err)
		} else {
			CurrentState.TerminusName = &terminusName
		}

		terminusVerion, err := utils.GetTerminusVersion(ctx, dynamicClient)
		if err != nil {
			klog.Error("get olares version error, ", err)
		} else {
			CurrentState.TerminusVersion = terminusVerion
		}

		inited, failed, err := utils.IsTerminusInitialized(ctx, dynamicClient)
		if err != nil {
			currentTerminusState = SystemError
			klog.Error("check olares initialized error, ", err)

			// check status error, report state as system error
			return nil
		}

		if step, err := utils.GetWizardStatus(ctx); err != nil {
			// Keep the last one: an empty step means there is none.
			klog.Error("get activation step error, ", err)
		} else {
			CurrentState.WizardStatus = step
		}

		if inited {
			currentTerminusState = TerminusRunning
			CurrentState.InitializedTime, err = utils.GetTerminusInitializedTime(ctx, kubeClient)
			if err != nil {
				klog.Error(err)
			}

			restarting, err := utils.SystemStartLessThan(1 * time.Minute) // uptime less then 1 minutes
			if err != nil {
				return err
			}

			// if the uptime is less than 3m, the pods running state maybe are fake.
			// waiting for the kublet checking the all pods state to update the real state
			if restarting {
				currentTerminusState = Restarting
				return nil
			}
			forgetFailedRemoval()

			return nil
		}

		if failed {
			currentTerminusState = InitializeFailed
			return nil
		}

		initing, err := utils.IsTerminusInitializing(ctx)
		if err != nil {
			return err
		}

		if initing {
			currentTerminusState = Initializing
			return nil
		}

		return nil
	} else {
		// some key pods are abnormal
		if stillInstalling(time.Now()) {
			currentTerminusState = Installing
			return nil
		}

		currentTerminusState = SystemError
	}

	return nil
}

// apiFailureLimit is how many polls in a row have to miss the cluster API before
// it counts as gone, so one slow answer does not show as an error.
const apiFailureLimit = 2

var apiFailures int

// refreshNodePlacement records which node of the cluster this is. A failure
// keeps the last answer: losing the control plane does not change what this
// node is, and that is when its role matters most to whoever is looking at it.
func refreshNodePlacement(ctx context.Context, client kubernetes.Interface) {
	nodes, err := utils.ListNodes(ctx)
	if err != nil || len(nodes) == 0 {
		return
	}
	name, _, role, err := utils.GetThisNodeName(ctx, client)
	if err != nil {
		klog.V(4).Info("find this node in the cluster, ", err)
		return
	}
	CurrentState.NodeName = name
	CurrentState.NodeRole = role
	CurrentState.NodeCount = len(nodes)
}

func WatchStatus(ctx context.Context, watchers []watcher.Watcher, postWatch func()) {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		run := func() {
			err := CheckCurrentStatus(ctx)
			if err != nil {
				klog.Warning("check olares status error, ", err)
			}

			for _, w := range watchers {
				if w == nil {
					klog.Warning("watcher is nil")
					continue
				}

				w.Watch(ctx)
			}

			postWatch()
		}

		for {
			select {
			case <-StateTrigger:
				run()
			case <-ticker.C:
				run()
			case <-ctx.Done():
				return
			}
		}
	}()
}

// stillInstalling says whether pods that are not ready are only starting for the
// first time. Once Olares was activated they are not: there is a password and
// data by then, and calling it an installation would treat them as absent.
func stillInstalling(now time.Time) bool {
	return CurrentState.InitializedTime == nil && CurrentState.InstallFinishedTime != nil &&
		now.Sub(*CurrentState.InstallFinishedTime) < 5*time.Minute
}
