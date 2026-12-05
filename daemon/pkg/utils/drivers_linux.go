//go:build linux && cgo
// +build linux,cgo

package utils

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/beclab/Olares/daemon/pkg/commands"
	mountutils "k8s.io/mount-utils"

	udev "github.com/jochenvg/go-udev"
	"github.com/rubiojr/go-usbmon"
	"k8s.io/klog/v2"
)

func detectdStorageDevices(ctx context.Context, bus string) (usbDevs []storageDevice, err error) {
	u := udev.Udev{}
	e := u.NewEnumerate()

	// Add some FilterAddMatchSubsystemDevtype
	e.AddMatchSubsystem("scsi")
	e.AddMatchProperty("DEVTYPE", "scsi_device")
	e.AddMatchIsInitialized()
	devices, err := e.Devices()
	if err != nil {
		return
	}

	var usbs []*udev.Device
	addDevice := func(ds []*udev.Device) {
		for _, d := range ds {
			if d.Properties()["ID_BUS"] == bus {
				usbs = append(usbs, d)
			} else if (d.Properties()["ID_BUS"] == "ata" || d.Properties()["ID_BUS"] == "scsi") &&
				d.Properties()["ID_USB_TYPE"] == "disk" &&
				bus == "usb" {
				usbs = append(usbs, d)
			}
		}
	}
	for _, device := range devices {
		ec := u.NewEnumerate()
		ec.AddMatchParent(device)
		ec.AddMatchSubsystem("block")
		ec.AddMatchProperty("DEVTYPE", "partition")
		ec.AddMatchIsInitialized()

		children, err := ec.Devices()
		if err != nil {
			return nil, err
		}

		if len(children) > 0 {
			addDevice(children)
		} else {
			ec := u.NewEnumerate()
			ec.AddMatchParent(device)
			ec.AddMatchSubsystem("block")
			ec.AddMatchProperty("DEVTYPE", "disk")
			ec.AddMatchIsInitialized()

			children, err = ec.Devices()
			if err != nil {
				return nil, err
			}

			addDevice(children)
		}

	}

	for _, device := range usbs {
		syspath := device.Syspath()
		// fmt.Println("devtype:", device.Devtype(),
		// 	"syspath: ", syspath,
		// 	"subsystem: ", device.Subsystem(),
		// )

		token := strings.Split(syspath, "/")
		devPath := filepath.Join("/dev", token[len(token)-1])
		klog.V(8).Info("device path:", device.Properties())
		vender := device.Properties()["ID_VENDOR"]
		if vender == "" {
			vender = device.Properties()["ID_USB_VENDOR"]
		}

		idSerial := device.Properties()["ID_SERIAL"]
		idSerialShort := device.Properties()["ID_SERIAL_SHORT"]
		idUsbSerial := device.Properties()["ID_USB_SERIAL"]
		idUsbSerialShort := device.Properties()["ID_USB_SERIAL_SHORT"]
		partUUID := device.Properties()["ID_PART_ENTRY_UUID"]

		usbDevs = append(usbDevs, storageDevice{
			DevPath:          devPath,
			Vender:           vender,
			IDSerial:         idSerial,
			IDSerialShort:    idSerialShort,
			IDUsbSerial:      idUsbSerial,
			IDUsbSerialShort: idUsbSerialShort,
			PartitionUUID:    partUUID,
		})
	}

	return
}

func DetectdUsbDevices(ctx context.Context) (usbDevs []storageDevice, err error) {
	return detectdStorageDevices(ctx, "usb")
}

func DetectdHddDevices(ctx context.Context) (usbDevs []storageDevice, err error) {
	return detectdStorageDevices(ctx, "ata")
}

func MonitorUsbDevice(ctx context.Context, cb func(action, serial string) error) error {
	filter := &usbmon.ActionFilter{Action: usbmon.ActionAll}
	devs, err := usbmon.ListenFiltered(ctx, filter)
	if err != nil {
		return err
	}

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case dev := <-devs:
				fmt.Printf("-- Device %s\n", dev.Action())
				fmt.Println("Serial: " + dev.Serial())
				fmt.Println("Path: " + dev.Path())
				fmt.Println("Vendor: " + dev.Vendor())

				if cb != nil && dev.Serial() != "" {
					err = cb(dev.Action(), dev.Serial())
					if err != nil {
						klog.Error("usb action callback error, ", err, ", ", dev.Action())
					}
				}
			}
		}
	}()

	klog.Info("start to monitor usb devices")
	return nil
}

// listMounts returns the mount points with /proc/mounts escapes (e.g. \040) decoded,
// so that paths and devices can be compared with the original values.
func listMounts() ([]mountutils.MountPoint, error) {
	list, err := mountutils.New("").List()
	if err != nil {
		return nil, err
	}

	for i := range list {
		list[i].Path = unescapeMountField(list[i].Path)
		list[i].Device = unescapeMountField(list[i].Device)
	}
	return list, nil
}

func getMountedPath(devs []storageDevice) ([]string, error) {
	list, err := listMounts()
	if err != nil {
		klog.Error("list mount path error, ", err)
		return nil, err
	}

	var paths []string
	for _, m := range list {
		if slices.ContainsFunc(devs, func(u storageDevice) bool { return u.DevPath == m.Device }) {
			klog.V(8).Infof("mount: %v, %v, %v", m.Path, m.Device, devs)
			paths = append(paths, m.Path)
		}
	}

	return paths, nil

}

func MountedUsbPath(ctx context.Context) ([]string, error) {
	usbs, err := DetectdUsbDevices(ctx)
	if err != nil {
		return nil, err
	}

	if len(usbs) == 0 {
		return nil, nil
	}

	return getMountedPath(usbs)
}

func MountedHddPath(ctx context.Context) ([]string, error) {
	hdds, err := DetectdHddDevices(ctx)
	if err != nil {
		return nil, err
	}

	if len(hdds) == 0 {
		return nil, nil
	}

	return getMountedPath(hdds)
}

func FilterBySerial(serial string) func(dev storageDevice) bool {
	return func(dev storageDevice) bool {
		for _, candidate := range [...]string{dev.IDSerial, dev.IDSerialShort, dev.IDUsbSerial, dev.IDUsbSerialShort} {
			if candidate != "" && strings.HasSuffix(serial, candidate) {
				return true
			}
		}
		return false
	}
}

func MountUsbDevice(ctx context.Context, mountBaseDir string, dev []storageDevice) (mountedPath []string, err error) {
	mounter := mountutils.New("")
	mountedList, err := listMounts()
	if err != nil {
		klog.Error("list mount path error, ", err)
		return nil, err
	}

	isMounted := func(devPath string) (bool, string) {
		for _, m := range mountedList {
			if devPath == m.Device {
				return true, m.Path
			}
		}

		return false, ""
	}

	for i, d := range dev {
		mountDirPrefix := d.Vender
		if mountDirPrefix == "" {
			mountDirPrefix = "disk"
		}
		mountDir := filepath.Join(mountBaseDir, fmt.Sprintf("%s-%d", mountDirPrefix, i))
		if ok, p := isMounted(d.DevPath); ok {
			mountedPath = append(mountedPath, p)
			continue
		}

		// try to make dir
		// try 100 another paths
		mkMountDir := mountDir
		foundDir := false
		for n := 0; n < 100; n++ {
			err = os.Mkdir(mkMountDir, 0755)
			if err != nil {
				if os.IsExist(err) {
					var empty bool
					empty, err = IsEmptyDir(mkMountDir)
					if err != nil {
						klog.Error("check dir is empty error, ", err)
						break
					}

					if !empty {
						mkMountDir = fmt.Sprintf("%s-%d", mountDir, n)
						continue
					}

					// exists a empty dir
					foundDir = true
					break
				}

				klog.Error("mkdir error, ", err, ", ", mkMountDir)
				return
			}

			// success to make empty mount dir
			foundDir = true
			break
		} // end loop retry

		if !foundDir {
			continue
		}

		options := []string{}
		fsType, err := getFsTypeOfDevice(ctx, d.DevPath)
		if err != nil {
			klog.Warning("get fs type of device error, ", err, ", ", d.DevPath)
		} else {
			if strings.Contains(fsType, "FAT") || strings.Contains(fsType, "NTFS") {
				options = append(options, "uid=1000", "gid=1000")
			}
		}

		if err = mounter.Mount(d.DevPath, mkMountDir, "", options); err != nil {
			klog.Warning("mount usb error, ", err, ", ", d.DevPath, ", ", mkMountDir)
			// clear the empty mount dir
			// do not use remove all, only remove the mount point path, assume it's an empty dir
			if err = os.Remove(mkMountDir); err != nil {
				klog.Error("remove the mount dir error, ", err)
			}

		} else {
			mountedPath = append(mountedPath, mkMountDir)
		}
	} // end loop dev

	return
}

func umountAndRemovePath(ctx context.Context, path string) error {
	mounter := mountutils.New("")
	err := mounter.Unmount(path)
	if err != nil {
		klog.Error("umount path error, ", err, ", ", path)
		return err
	}

	// do not use remove all, only remove the mount point path, assume it's an empty dir
	if err = os.Remove(path); err != nil {
		klog.Error("remove mount point error, ", err)
	}

	return err
}

// check the cifs mount point if the network is broken
// since the cifs will reconnect by itself, so if network broken for 2 minutes,
// we think it's really broken
type latestConnected struct {
	lastCheck time.Time
	invalid   bool
}

var hostsLastestConnected map[string]latestConnected = map[string]latestConnected{}

// tryConnect try to connect to a samba service with specified host and port.
func tryConnect(host string, port string) bool {
	timeout := time.Second * 2
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), timeout)
	if err != nil {
		klog.Errorf("Try to connect: %s:%s err=%v", host, port, err)
		return false
	}
	if conn != nil {
		defer conn.Close()
		return true
	}

	return false
}

func cifsBroken(mountPoint *mountutils.MountPoint) (broken, invalid bool) {
	if strings.HasPrefix(mountPoint.Device, "//") {
		token := strings.Split(strings.TrimPrefix(mountPoint.Device, "//"), "/")
		if len(token) > 0 {
			host := token[0]
			port := "445" // default samba port

			if ok := tryConnect(host, port); ok {
				hostsLastestConnected[host] = latestConnected{time.Now(), false}
				return false, false
			}

			lastestConnection, ok := hostsLastestConnected[host]
			if !ok || lastestConnection.invalid == false {
				lastestConnection = latestConnected{time.Now(), true}
			} else {
				lastestConnection.invalid = true
			}
			hostsLastestConnected[host] = lastestConnection

			// cannot be connected
			if time.Since(lastestConnection.lastCheck) > 2*time.Minute {
				return true, true
			} else {
				return false, true
			}
		}
	}

	return false, false
}

func IsCifsInvalid(mountPoint *mountutils.MountPoint) bool {
	if strings.HasPrefix(mountPoint.Device, "//") {
		token := strings.Split(strings.TrimPrefix(mountPoint.Device, "//"), "/")
		if len(token) > 0 {
			host := token[0]

			if connection, ok := hostsLastestConnected[host]; ok {
				return connection.invalid
			}
		}
	}

	return false
}

func IsNfsInvalid(mountPoint *mountutils.MountPoint) bool {
	// TODO: implement nfs invalid check logic,
	// currently we have not found a good way to check nfs mount is valid or not,
	// since nfs client will retry to connect server by itself, so we just return false here,
	// and we will check the nfs server status in controller level before mount
	return false
}

/*
umount mount point if it's an usb device and remove the mount point path
*/
func UmountUsbDevice(ctx context.Context, path string) error {
	paths, err := MountedUsbPath(ctx)
	if err != nil {
		return err
	}

	if slices.Contains(paths, path) {
		return umountAndRemovePath(ctx, path)
	}

	return errors.New("not a mounted usb path")
}

var (
	brokenMounts   []string
	brokenMountsMu sync.RWMutex
)

func UmountOrRecordBrokenMounts(ctx context.Context, baseDir string) error {
	list, err := listMounts()
	if err != nil {
		klog.Error("list mount path error, ", err)
		return err
	}

	var currentBrokenMounts []string
	for _, m := range list {
		if strings.HasPrefix(m.Path, baseDir) && !strings.HasPrefix(m.Path, path.Join(baseDir, "ai")) {
			if r := checkMount(m.Path, time.Second); r.Broken {

				switch m.Type {
				case "cifs", "nfs", "nfs4":
					// record the broken mount record, and notify via the files API
					currentBrokenMounts = append(currentBrokenMounts, m.Path)
				default:
					klog.Infof("broken mountpoint: %v, %v, %v", m.Path, m.Device, r.Reason)
					if err = umountAndRemovePath(ctx, m.Path); err != nil {
						return err
					}
				}
			} else if !isDeviceExists(m.Device) {
				klog.Infof("device not exists mountpoint: %v, %v", m.Path, m.Device)
				if err = umountAndRemovePath(ctx, m.Path); err != nil {
					return err
				}
			}
		}
	}

	updatedBrokenMounts := slices.Clone(currentBrokenMounts)
	brokenMountsMu.Lock()
	brokenMountsChanged := !slices.Equal(brokenMounts, updatedBrokenMounts)
	brokenMounts = updatedBrokenMounts
	brokenMountsMu.Unlock()

	if len(updatedBrokenMounts) > 0 || brokenMountsChanged {
		klog.Infof("current broken mounts: %v", updatedBrokenMounts)
		// notify broken mounts
		NotifyBrokenMounts(ctx)
	}
	return nil
}

func IsBrokenMount(path string) bool {
	brokenMountsMu.RLock()
	defer brokenMountsMu.RUnlock()

	return slices.Contains(brokenMounts, path)
}

func IsManagedMount(mountPath string) bool {
	return strings.HasPrefix(mountPath, commands.MOUNT_BASE_DIR) && !strings.HasPrefix(mountPath, path.Join(commands.MOUNT_BASE_DIR, "ai")+"/")
}

// apt install cifs-utils
func MountSambaDriver(ctx context.Context, mountBaseDir string, smbPath string, user, pwd string) error {
	mounter := mountutils.New("")

	if !strings.HasPrefix(smbPath, "//") {
		return fmt.Errorf("invalid samba shared path, %v", smbPath)
	}

	smbPath = strings.TrimRight(smbPath, "/")
	pathToken := strings.Split(strings.TrimLeft(smbPath, "//"), "/")
	if len(pathToken) < 2 {
		return fmt.Errorf("invalid samba shared path, %v", smbPath)
	}

	sharePath := pathToken[len(pathToken)-1]
	mntPath := filepath.Join(mountBaseDir, sharePath)
	err := os.MkdirAll(mntPath, 0755)
	if err != nil {
		klog.Error("create mount path error, ", err)
		return err
	}

	var opts []string
	if user != "" {
		opts = append(opts, "user="+user)
	}
	if pwd != "" {
		opts = append(opts, "password="+pwd)
	}

	// check duplicate mount
	mountedPath, err := MountedPath(ctx)
	if err != nil {
		klog.Warning("list mounted path error, ", err)
	} else {
		for _, m := range mountedPath {
			if m.Path == mntPath {
				return errors.New("duplicate mounted path")
			}
		}
	}

	tryOpts := append(opts, "uid=1000", "gid=1000", "cache=none", "fsc", "noserverino")
	err = mounter.Mount(smbPath, mntPath, "cifs", tryOpts)
	if err != nil {
		// maybe it's an older version cifs, option "fsc" is not supported, retry without it
		klog.Warning("mount path as rw error, ", err, ", retry without fsc option")
		tryOpts := append(opts, "uid=1000", "gid=1000", "cache=none", "noserverino")
		err = mounter.Mount(smbPath, mntPath, "cifs", tryOpts)
		if err != nil {

			klog.Error("mount path as rw error, ", err)

			// retry to mount as read-only
			tryOpts = append(tryOpts, "ro")
			err = mounter.Mount(smbPath, mntPath, "cifs", tryOpts)
			if err != nil {
				if e := os.Remove(mntPath); e != nil {
					klog.Error("remove dir error, ", e, ", ", mntPath)
				}
			}
		}
	}

	return err
}

func UmountSambaDriver(ctx context.Context, mountDir string) error {
	mounter := mountutils.New("")

	err := mounter.Unmount(mountDir)
	if err != nil {
		klog.Error("umount path error, ", err)
		return err
	}

	return os.Remove(mountDir)
}

func ForceMountHdd(ctx context.Context) {
	devs, err := DetectdHddDevices(ctx)
	if err != nil {
		klog.Error("detect hdd devices error, ", err)
		return
	}

	if len(devs) > 0 {
		mounted, err := getMountedPath(devs)
		if err != nil {
			klog.Error("get mounted hdd error, ", err)
			return
		}

		if len(mounted) < len(devs) {
			cmd := exec.CommandContext(ctx, "mount", "-a")
			cmd.Env = os.Environ()
			output, err := cmd.CombinedOutput()
			klog.Info(string(output))

			if err != nil {
				klog.Error("exec cmd error, ", err, ", mount -a")
				return
			}

			// chown
			mounted, err = getMountedPath(devs)
			if err != nil {
				klog.Error("get mounted hdd error, ", err)
				return
			}

			for _, m := range mounted {
				if !strings.HasPrefix(m, commands.OS_ROOT_DIR) {
					// ignore out of control path
					continue
				}
				cmd := exec.CommandContext(ctx, "chown", "-R", "1000:1000", m)
				cmd.Env = os.Environ()
				output, err = cmd.CombinedOutput()
				klog.Info(string(output))
				if err != nil {
					klog.Error("exec cmd error, ", err, ", chown -R 1000:1000 ", m)
				}
			}
		}
	}
}

func isReadOnly(mp *mountutils.MountPoint) bool {
	return slices.Contains(mp.Opts, "ro")
}

func MountedSambaPath(ctx context.Context) ([]mountedPath, error) {
	list, err := listMounts()
	if err != nil {
		klog.Error("list mount path error, ", err)
		return nil, err
	}

	var paths []mountedPath
	for _, m := range list {
		if m.Type == "cifs" {
			paths = append(paths, mountedPath{m.Path, SMB, IsBrokenMount(m.Path), "", "", "", m.Device, isReadOnly(&m), IsManagedMount(m.Path)})
		}
	}

	return paths, nil

}

func MountedPath(ctx context.Context) ([]mountedPath, error) {
	usbs, err := DetectdUsbDevices(ctx)
	if err != nil {
		return nil, err
	}

	hdds, err := DetectdHddDevices(ctx)
	if err != nil {
		return nil, err
	}

	list, err := listMounts()
	if err != nil {
		klog.Error("list mount path error, ", err)
		return nil, err
	}

	var paths []mountedPath
	for _, m := range list {
		idx := -1
		switch {
		case func() bool {
			idx = slices.IndexFunc(usbs, func(u storageDevice) bool { return u.DevPath == m.Device })
			return idx >= 0
		}():
			paths = append(paths, mountedPath{m.Path, USB, false, usbs[idx].IDSerial, usbs[idx].IDSerialShort, usbs[idx].PartitionUUID, "", false, IsManagedMount(m.Path)})
		case func() bool {
			idx = slices.IndexFunc(hdds, func(u storageDevice) bool { return u.DevPath == m.Device })
			return idx >= 0
		}():
			paths = append(paths, mountedPath{m.Path, HDD, false, hdds[idx].IDSerial, hdds[idx].IDSerialShort, hdds[idx].PartitionUUID, "", false, IsManagedMount(m.Path)})
		case m.Type == "cifs":
			paths = append(paths, mountedPath{m.Path, SMB, IsBrokenMount(m.Path), "", "", "", m.Device, isReadOnly(&m), IsManagedMount(m.Path)})
		case m.Type == "nfs", m.Type == "nfs4":
			paths = append(paths, mountedPath{m.Path, NFS, IsBrokenMount(m.Path), "", "", "", m.Device, isReadOnly(&m), IsManagedMount(m.Path)})
		}

	}

	return paths, nil
}

type result struct {
	Mount   string `json:"mount"`
	Broken  bool   `json:"broken"`
	Reason  string `json:"reason,omitempty"`
	Elapsed string `json:"elapsed,omitempty"`
}

func checkMount(mountPoint string, timeout time.Duration) result {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// Use /usr/bin/stat if exists, else fallback to ls -ld
	statPath := "/usr/bin/stat"
	if _, err := os.Stat(statPath); os.IsNotExist(err) {
		statPath = "/bin/ls"
	}

	var cmd *exec.Cmd
	// if stat exists, call stat <mountpoint>, else ls -ld <mountpoint>
	if strings.HasSuffix(statPath, "stat") {
		cmd = exec.CommandContext(ctx, statPath, mountPoint)
	} else {
		cmd = exec.CommandContext(ctx, statPath, "-ld", mountPoint)
	}

	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)

	res := result{
		Mount:   mountPoint,
		Broken:  false,
		Reason:  "",
		Elapsed: elapsed.String(),
	}

	if ctx.Err() == context.DeadlineExceeded {
		res.Broken = true
		res.Reason = "timeout"
		return res
	}

	if err != nil {
		// check output or error for common broken indicators
		outStr := strings.ToLower(string(out) + " " + err.Error())
		switch {
		case strings.Contains(outStr, "stale"):
			res.Broken = true
			res.Reason = "stale file handle"
		case strings.Contains(outStr, "input/output error") || strings.Contains(outStr, "i/o error"):
			res.Broken = true
			res.Reason = "input/output error"
		case strings.Contains(outStr, "transport endpoint is not connected"):
			res.Broken = true
			res.Reason = "transport endpoint not connected"
		case strings.Contains(outStr, "permission denied"):
			// permission denied doesn't mean broken; mark as not broken but note reason
			res.Broken = false
			res.Reason = "permission denied"
		default:
			// Unknown error - mark as broken (conservative), include text
			res.Broken = true
			res.Reason = "error: " + strings.TrimSpace(outStr)
		}
	}
	return res
}

func isDeviceExists(devicePath string) bool {
	if !strings.HasPrefix(devicePath, "/dev") {
		return true
	}

	if strings.HasPrefix(devicePath, "/dev/mapper/") {
		return true
	}

	_, err := os.Stat(devicePath)
	return !os.IsNotExist(err)
}

func getFsTypeOfDevice(ctx context.Context, devicePath string) (string, error) {
	// output format
	// {
	// "blockdevices": [
	// 	{
	// 		"fstype": "ext4"
	// 	}
	// ]
	// }
	cmd := exec.CommandContext(ctx, "lsblk", "-f", devicePath, "-o", "fstype", "-J")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}

	var result struct {
		BlockDevices []struct {
			FsType string `json:"fstype"`
		} `json:"blockdevices"`
	}

	if err := json.Unmarshal(output, &result); err != nil {
		return "", err
	}

	if len(result.BlockDevices) == 0 {
		return "", fmt.Errorf("no block devices found for %s", devicePath)
	}

	return result.BlockDevices[0].FsType, nil
}

func MountNfsDriver(ctx context.Context, mountBaseDir, mountPath string, nfsServer, nfsPath string) error {
	mounter := mountutils.New("")

	if mountPath == "" || mountPath == "." || mountPath == ".." ||
		strings.ContainsAny(mountPath, "/\x00") {
		return fmt.Errorf("invalid mount path name: %s", mountPath)
	}

	mntPath := filepath.Join(mountBaseDir, mountPath)
	err := os.MkdirAll(mntPath, 0755)
	if err != nil {
		klog.Error("create mount path error, ", err)
		return err
	}

	var opts []string

	// check duplicate mount
	mountedPath, err := MountedPath(ctx)
	if err != nil {
		klog.Warning("list mounted path error, ", err)
	} else {
		for _, m := range mountedPath {
			if m.Path == mntPath {
				return errors.New("duplicate mounted path")
			}
		}
	}

	nfsMountPath := fmt.Sprintf("%s:%s", nfsServer, nfsPath)
	// unsuppoted nfs v4
	// opts = append(opts, "uid=1000", "gid=1000")
	err = mounter.Mount(nfsMountPath, mntPath, "nfs", opts)
	if err != nil {
		klog.Error("mount path as rw error, ", err)

		// retry to mount as read-only
		opts = append(opts, "ro")
		err = mounter.Mount(nfsMountPath, mntPath, "nfs", opts)
		if err != nil {
			if e := os.Remove(mntPath); e != nil {
				klog.Error("remove dir error, ", e, ", ", mntPath)
			}
		}
	}

	return err
}

func UmountNfsDriver(ctx context.Context, mountDir string) error {
	mounter := mountutils.New("")

	err := mounter.Unmount(mountDir)
	if err != nil {
		klog.Error("umount nfs path error, ", err)
		return err
	}

	return os.Remove(mountDir)
}

func ListNfsDriver(ctx context.Context, nfsServer string) ([]nfsSharedPath, error) {
	cmd := exec.CommandContext(ctx, "showmount", "-e", nfsServer, "--no-headers")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, err
	}

	var nfsPaths []nfsSharedPath
	lines := strings.Split(string(output), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		nfsPaths = append(nfsPaths, nfsSharedPath{
			Path: strings.TrimSpace(fields[0]),
			Acl:  strings.TrimSpace(fields[1]),
		})
	}

	return nfsPaths, nil
}
