package commands

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"k8s.io/klog/v2"
)

var (
	INSTALLED_VERSION     = ""
	KUBE_TYPE             = "k3s"
	COMMAND_BASE_DIR      = "" // deprecated shell command base dir
	OLARES_CDN_SERVICE    = "https://cdn.olares.com"
	OLARES_REMOTE_SERVICE = "https://api.olares.com"
	// OLARES_DID_SERVICE overrides OLARES_REMOTE_SERVICE for DID resolution
	// only; empty means use OLARES_REMOTE_SERVICE.
	OLARES_DID_SERVICE = ""

	OS_ROOT_DIR            = "/olares"
	INSTALLING_PID_FILE    = "installing.pid"
	UNINSTALLING_PID_FILE  = "uninstalling.pid"
	CHANGINGIP_PID_FILE    = "changingip.pid"
	UPGRADE_TARGET_FILE    = "upgrade.target"
	PREV_IP_TO_CHANGE_FILE = ".prev_ip"
	PREV_IP_CHANGE_FAILED  = ".ip_change_failed"
	INSTALL_LOCK           = ".installed"
	INSTALL_FAILED_MARK    = ".install-failed"
	LOG_FILE               = "install.log"
	TERMINUS_BASE_DIR      = ""
	MOUNT_BASE_DIR         = path.Join(OS_ROOT_DIR, "share")
	MOUNT_RECORDS_FILE     = "/etc/mounttab"
	PREPARE_LOCK           = ".prepared"
	REDIS_CONF             = OS_ROOT_DIR + "/data/redis/etc/redis.conf"
	EXPORT_POD_LOGS_DIR    = "Home/pod_logs"

	// CLUSTER_OPERATIONS_DIR holds one record per cluster-wide power
	// operation. They are kept on disk because the thing they describe takes
	// the machine that would otherwise remember them down.
	CLUSTER_OPERATIONS_DIR = "cluster-operations"

	ProgressNumFinished = 100
)

var (
	ErrInvalidParam = errors.New("invalid param")
)

func Init() {
	baseDir := mustEnv("BASE_DIR")
	INSTALLED_VERSION = mustEnv("INSTALLED_VERSION")
	KUBE_TYPE = os.Getenv("KUBE_TYPE")

	TERMINUS_BASE_DIR = baseDir
	INSTALLING_PID_FILE = filepath.Join(baseDir, INSTALLING_PID_FILE)
	UNINSTALLING_PID_FILE = filepath.Join(baseDir, UNINSTALLING_PID_FILE)
	CHANGINGIP_PID_FILE = filepath.Join(baseDir, CHANGINGIP_PID_FILE)
	UPGRADE_TARGET_FILE = filepath.Join(baseDir, UPGRADE_TARGET_FILE)
	INSTALL_LOCK = filepath.Join(baseDir, INSTALL_LOCK)
	INSTALL_FAILED_MARK = filepath.Join(baseDir, INSTALL_FAILED_MARK)
	PREPARE_LOCK = filepath.Join(baseDir, PREPARE_LOCK)
	PREV_IP_TO_CHANGE_FILE = filepath.Join(baseDir, PREV_IP_TO_CHANGE_FILE)
	PREV_IP_CHANGE_FAILED = filepath.Join(baseDir, PREV_IP_CHANGE_FAILED)
	CLUSTER_OPERATIONS_DIR = filepath.Join(baseDir, CLUSTER_OPERATIONS_DIR)

	COMMAND_BASE_DIR = filepath.Join(baseDir, "versions", "v"+INSTALLED_VERSION)
	LOG_FILE = filepath.Join(COMMAND_BASE_DIR, "logs", LOG_FILE)

	klog.Info("var INSTALLING_PID_FILE, ", INSTALLING_PID_FILE)
	klog.Info("var UNINSTALLING_PID_FILE, ", UNINSTALLING_PID_FILE)
	klog.Info("var CHANGINGIP_PID_FILE, ", CHANGINGIP_PID_FILE)
	klog.Info("var INSTALL_LOCK, ", INSTALL_LOCK)
	klog.Info("var PREPARE_LOCK, ", PREPARE_LOCK)
	klog.Info("var COMMAND_BASE_DIR, ", COMMAND_BASE_DIR)
	klog.Info("var LOG_FILE, ", LOG_FILE)
	klog.Info("var MOUNT_BASE_DIR, ", MOUNT_BASE_DIR)
	klog.Info("var CLUSTER_OPERATIONS_DIR, ", CLUSTER_OPERATIONS_DIR)
}

// DIDGateURL is the URL olaresd resolves Olares names against.
func DIDGateURL() (string, error) {
	base := OLARES_DID_SERVICE
	if base == "" {
		base = OLARES_REMOTE_SERVICE
	}
	u, err := url.JoinPath(base, "/did/1.0/name/")
	if err != nil {
		return "", fmt.Errorf("invalid DID service URL %q: %w", base, err)
	}
	return u, nil
}

func mustEnv(env string) string {
	e := strings.TrimSpace(os.Getenv(env))
	if e == "" {
		panic(fmt.Errorf("env [%s] value is empty", env))
	}

	return e
}
