package utils

import (
	"context"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const networkBootstrapRelease = "olares-network-bootstrap"

// InstallNetworkBootstrap installs the network rules needed before app-service
// starts. The chart owns these objects throughout their lifetime.
func InstallNetworkBootstrap(ctx context.Context, config *rest.Config, installerDir string) error {
	const namespace = "os-mesh"
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	core := kube.CoreV1()
	service, err := core.Services(metav1.NamespaceDefault).Get(ctx, "kubernetes", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read Kubernetes API Service: %w", err)
	}
	endpoints, err := core.Endpoints(metav1.NamespaceDefault).Get(ctx, "kubernetes", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read Kubernetes API endpoints: %w", err)
	}
	targets, err := networkBootstrapAPITargets(service, endpoints)
	if err != nil {
		return err
	}
	cfg, settings, err := InitConfig(config, namespace)
	if err != nil {
		return err
	}
	chart := filepath.Join(installerDir, "wizard", "config", "network-bootstrap")
	if err := UpgradeCharts(ctx, cfg, settings, networkBootstrapRelease, chart, "", namespace,
		map[string]any{"apiTargets": targets}, false); err != nil {
		return fmt.Errorf("install platform network bootstrap: %w", err)
	}
	return nil
}

func networkBootstrapAPITargets(service *corev1.Service, endpoints *corev1.Endpoints) ([]map[string]any, error) {
	if service.Spec.Type != corev1.ServiceTypeClusterIP || len(service.Spec.Selector) != 0 ||
		!service.DeletionTimestamp.IsZero() || !endpoints.DeletionTimestamp.IsZero() {
		return nil, fmt.Errorf("expected a live Kubernetes API Service and control-plane endpoints")
	}
	type target struct {
		cidr string
		port int32
	}
	add := func(targets map[target]bool, address string, port int32) {
		ip, err := netip.ParseAddr(address)
		if err == nil && ip.Zone() == "" && !ip.IsUnspecified() && !ip.IsMulticast() && port > 0 && port <= 65535 {
			ip = ip.Unmap()
			targets[target{netip.PrefixFrom(ip, ip.BitLen()).String(), port}] = true
		}
	}
	vips, peers := map[target]bool{}, map[target]bool{}
	for _, port := range service.Spec.Ports {
		if port.Name == "https" && port.Protocol == corev1.ProtocolTCP {
			for _, address := range append(slices.Clone(service.Spec.ClusterIPs), service.Spec.ClusterIP) {
				add(vips, address, port.Port)
			}
		}
	}
	for _, subset := range endpoints.Subsets {
		for _, port := range subset.Ports {
			if port.Name == "https" && port.Protocol == corev1.ProtocolTCP {
				for _, address := range subset.Addresses {
					add(peers, address.IP, port.Port)
				}
			}
		}
	}
	if len(vips) == 0 || len(peers) == 0 {
		return nil, fmt.Errorf("cannot verify Kubernetes API HTTPS Service and ready endpoints")
	}
	for peer := range peers {
		vips[peer] = true
	}
	keys := make([]target, 0, len(vips))
	for key := range vips {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b target) int {
		if a.cidr == b.cidr {
			return int(a.port - b.port)
		}
		if a.cidr < b.cidr {
			return -1
		}
		return 1
	})
	values := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		value := map[string]any{"cidr": key.cidr, "port": key.port}
		if peers[key] {
			value["controlPlane"] = true
		}
		values = append(values, value)
	}
	return values, nil
}
