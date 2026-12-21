package utils

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/daemon/pkg/commands"
	"github.com/go-resty/resty/v2"
	"github.com/shirou/gopsutil/disk"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
)

type MountedPathDetail struct {
	disk.UsageStat `json:",inline"`
	Type           string `json:"type"`
	Invalid        bool   `json:"invalid"`
	IDSerial       string `json:"id_serial"`
	IDSerialShort  string `json:"id_serial_short"`
	PartitionUUID  string `json:"partition_uuid"`
	Device         string `json:"device"`
	ReadOnly       bool   `json:"read_only"`
}

func NotifyBrokenMounts(ctx context.Context) {
	// find the master files pod
	client, err := GetKubeClient()
	if err != nil {
		klog.Error("failed to get kube client: ", err)
		return
	}

	pods, err := client.CoreV1().Pods("os-framework").List(ctx, metav1.ListOptions{LabelSelector: "app=files"})
	if err != nil {
		klog.Error("failed to list pods: ", err)
		return
	}

	nodeName, nodeIP, nodeRole, err := GetThisNodeName(ctx, client)
	if err != nil {
		klog.Error("failed to get this node name: ", err)
		return
	}

	for _, pod := range pods.Items {
		if pod.Spec.NodeName == nodeName && nodeRole == "master" {
			status := pod.Status.Phase
			if status != "Running" {
				klog.Warningf("pod %s is not running, status: %s, skip", pod.Name, status)
				continue
			}

			ip := pod.Status.PodIP
			if ip == "" {
				klog.Warningf("pod %s has no IP, skip", pod.Name)
				return
			}

			mountedPath, err := GetMountedPathDetail(ctx, func(us *disk.UsageStat) *disk.UsageStat {
				path := us.Path
				if strings.HasPrefix(path, commands.MOUNT_BASE_DIR) {
					path = strings.TrimPrefix(path, commands.MOUNT_BASE_DIR+"/")
				} else {
					// not in cluster path, ignore
					return nil
				}

				us.Path = path

				return us
			})
			if err != nil {
				klog.Error("failed to get mounted path detail: ", err)
				return
			}

			// A meshed Files Pod accepts host reports only through the local socket.
			if mode, ok := pod.Annotations["files.olares.io/mount-reports"]; ok {
				if mode != "unix" || pod.Spec.ServiceAccountName != "files-server" || pod.UID == "" || strings.Trim(string(pod.UID), "0123456789abcdef-") != "" {
					klog.Error("unverified Files mount reporter")
					return
				}
				if mountedPath == nil {
					mountedPath = []*MountedPathDetail{}
				}
				if err := reportLocalMounts(ctx, "/run/olares-files/"+string(pod.UID)+".sock", mountedPath); err != nil {
					klog.Errorf("local Files mount report failed: %v", err)
				}
				return
			}
			// Older DaemonSets during an upgrade still use #4705's TCP listener.
			dialer := &net.Dialer{Timeout: 5 * time.Second}
			if local := net.ParseIP(nodeIP); local != nil {
				dialer.LocalAddr = &net.TCPAddr{IP: local}
			}
			httpClient := resty.New().
				SetTimeout(5 * time.Second).
				SetTransport(&http.Transport{DialContext: dialer.DialContext})
			post := func(hostPort string) (*resty.Response, error) {
				return httpClient.R().
					SetContext(ctx).
					SetHeader("Content-Type", "application/json").
					SetBody(mountedPath).Post("http://" + hostPort + "/api/mounted_states/")
			}
			res, err := post(net.JoinHostPort(ip, filesInternalPort))
			if err != nil {
				klog.Warningf("files internal port unreachable, trying port 80: %v", err)
				res, err = post(ip)
			}

			if err != nil {
				klog.Error("failed to send notification: ", err)
				return
			}

			if res.StatusCode() != 200 {
				klog.Error("failed to send notification, status code: ", res.StatusCode())
				return
			}

			klog.Infof("successfully sent broken mount notification to pod %s", pod.Name)
			return
		}
	}

	klog.Warning("no files pod found on this node to notify")
}

// The kernel restricts the local socket to root. Never retry this request
// over TCP if the new Files listener is unavailable.
func reportLocalMounts(ctx context.Context, socket string, paths []*MountedPathDetail) error {
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	resp, err := resty.New().SetTransport(transport).SetTimeout(5 * time.Second).SetRedirectPolicy(resty.NoRedirectPolicy()).R().
		SetContext(ctx).SetBody(paths).Post("http://localhost/api/mounted_states/")
	if err != nil {
		return err
	}
	if resp.StatusCode() != http.StatusOK {
		return fmt.Errorf("Files returned HTTP %d", resp.StatusCode())
	}
	return nil
}

// filesInternalPort is the files pod's internal listener (files-service port
// "internal"), where files takes mount reports.
const filesInternalPort = "8081"

func GetMountedPathDetail(ctx context.Context, mutate func(*disk.UsageStat) *disk.UsageStat) ([]*MountedPathDetail, error) {
	paths, err := MountedPath(ctx)
	if err != nil {
		return nil, err
	}

	klog.Info("mounted path, ", paths)

	var res []*MountedPathDetail
	var mountedMountPoints []string
	for _, p := range paths {
		mountedMountPoints = append(mountedMountPoints, p.Path)
		u := &disk.UsageStat{Path: p.Path}
		if !p.Invalid && p.Managed {
			u, err = disk.UsageWithContext(ctx, p.Path)
			if err != nil {
				klog.Error("get path usage error, ", err, ", ", p)

				u = &disk.UsageStat{Path: p.Path}
				p.Invalid = true
			}
		}

		if mutate != nil {
			u = mutate(u)
		}

		if u != nil {
			res = append(res, &MountedPathDetail{
				*u,
				string(p.Type),
				p.Invalid,
				p.IDSerial,
				p.IDSerialShort,
				p.PartitionUUID,
				p.Device,
				p.ReadOnly,
			})
		}
	}

	records, err := LoadMountRecords(commands.MOUNT_RECORDS_FILE)
	if err != nil {
		klog.Warning("load mount records error, ", err)
	}
	for _, r := range records {
		if r.Type != SMB && r.Type != NFS {
			continue
		}
		if slices.Contains(mountedMountPoints, r.MountPoint) {
			continue
		}
		device := r.SmbPath
		if r.Type == NFS {
			device = r.Server + ":" + r.NfsPath
		}
		u := &disk.UsageStat{Path: r.MountPoint}
		if mutate != nil {
			u = mutate(u)
		}
		if u != nil {
			res = append(res, &MountedPathDetail{
				*u,
				string(r.Type),
				true,
				"",
				"",
				"",
				device,
				false,
			})
		}
	}

	return res, nil
}
