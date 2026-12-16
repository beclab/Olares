package zotregistry

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/daemon/pkg/containerd"
	"github.com/beclab/Olares/daemon/pkg/utils"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/klog/v2"
)

// Run reconciles the containerd credentials on this node. A periodic pass
// handles initial cache sync, retries, and repairs files changed on disk.
func Run(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	events := utils.ZotRegistryEvents()
	for ctx.Err() == nil {
		if err := reconcile(); err != nil {
			klog.Errorf("Reconcile local zot registry configuration: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-events:
		case <-ticker.C:
		}
	}
}

func reconcile() error {
	state, err := utils.ReadZotRegistryState()
	if err != nil || state == nil {
		return err
	}
	hosts, endpoint, password, stateErr := desiredConfig(state)
	if err := containerd.ReconcileZotRegistryHosts(hosts, endpoint, password); err != nil {
		return err
	}
	return stateErr
}

func desiredConfig(state *utils.ZotRegistryState) ([]string, string, []byte, error) {
	if state.Service == nil || state.Secret == nil {
		return nil, "", nil, nil
	}
	password := state.Secret.Data["password"]
	if len(password) == 0 || len(password) > 72 || bytes.IndexByte(password, 0) >= 0 {
		return nil, "", nil, fmt.Errorf("zot-node-auth Secret has an invalid password")
	}
	ip := net.ParseIP(state.Service.Spec.ClusterIP)
	if state.Service.Spec.Type != corev1.ServiceTypeClusterIP || ip == nil {
		return nil, "", nil, fmt.Errorf("zot Service must have a ClusterIP")
	}
	for _, port := range state.Service.Spec.Ports {
		if port.Name == "registry" && port.Port > 0 && port.Port <= 65535 {
			return registryHosts(state.Users), net.JoinHostPort(ip.String(), strconv.Itoa(int(port.Port))), password, nil
		}
	}
	return nil, "", nil, fmt.Errorf("zot Service has no valid registry port")
}

func registryHosts(users []*unstructured.Unstructured) []string {
	var hosts []string
	for _, user := range users {
		annotations := user.GetAnnotations()
		userState, _, _ := unstructured.NestedString(user.Object, "status", "state")
		ephemeral, _ := strconv.ParseBool(annotations["bytetrade.io/is-ephemeral"])
		zone := strings.ToLower(strings.TrimSuffix(annotations["bytetrade.io/zone"], "."))
		if userState != "Created" || user.GetDeletionTimestamp() != nil || ephemeral || zone == "" {
			continue
		}
		for _, host := range []string{"registry." + zone, "registry." + user.GetName() + ".olares.local"} {
			if len(validation.IsDNS1123Subdomain(host)) == 0 {
				hosts = append(hosts, host)
			}
		}
	}
	return hosts
}
