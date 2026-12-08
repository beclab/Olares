package provider

import (
	"context"
	"net/netip"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Matches the default Pod subnet configured by the Olares installer.
const defaultRegistryPodCIDR = "10.233.64.0/18"

func registryPodCIDRs(ctx context.Context, reader client.Reader) []string {
	var pools unstructured.UnstructuredList
	pools.SetGroupVersionKind(schema.GroupVersionKind{
		Group: "crd.projectcalico.org", Version: "v1", Kind: "IPPoolList",
	})
	// Calico IPAM can allocate addresses outside the Node's spec.podCIDRs.
	if err := reader.List(ctx, &pools); err != nil {
		if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) || apierrors.IsForbidden(err) {
			klog.V(2).Infof("Calico workload pools unavailable, using default registry Pod CIDR: %v", err)
			return []string{defaultRegistryPodCIDR}
		}
		klog.Warningf("Cannot read Calico workload pools for registry access: %v", err)
		return nil
	}

	var cidrs []string
	for _, pool := range pools.Items {
		uses, found, err := unstructured.NestedStringSlice(pool.Object, "spec", "allowedUses")
		if err != nil || (found && len(uses) != 0 && !slices.Contains(uses, "Workload")) {
			continue
		}
		raw, _, _ := unstructured.NestedString(pool.Object, "spec", "cidr")
		prefix, err := netip.ParsePrefix(raw)
		if err == nil && prefix.Bits() > 0 {
			cidrs = append(cidrs, prefix.Masked().String())
		}
	}
	slices.Sort(cidrs)
	return slices.Compact(cidrs)
}
