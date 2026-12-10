package utils

import (
	"fmt"

	"helm.sh/helm/v3/pkg/kube"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
)

const namespaceTrafficGroupLabel = "traffic.olares.io/group"

type trafficGroupHelmClient struct {
	*kube.Client
}

func (c *trafficGroupHelmClient) Update(original, target kube.ResourceList, force bool) (*kube.Result, error) {
	if err := omitHelmTrafficGroupLabels(original, target, force); err != nil {
		return nil, err
	}
	return c.Client.Update(original, target, force)
}

func (c *trafficGroupHelmClient) UpdateThreeWayMerge(original, target kube.ResourceList, force bool) (*kube.Result, error) {
	if err := omitHelmTrafficGroupLabels(original, target, force); err != nil {
		return nil, err
	}
	return c.Client.UpdateThreeWayMerge(original, target, force)
}

// Helm computes deletions from the old manifest and additions from the new one.
// Ignore the controller-owned label on both sides of that comparison, including
// when a rollback targets a revision that still declares the label.
func omitHelmTrafficGroupLabels(original, target kube.ResourceList, force bool) error {
	for _, list := range []kube.ResourceList{original, target} {
		for _, info := range list {
			if info.Mapping.GroupVersionKind != corev1.SchemeGroupVersion.WithKind("Namespace") {
				continue
			}
			switch info.Name {
			case "os-network", "os-gateway", "os-mesh", "os-app-access":
			default:
				continue
			}
			if force {
				return fmt.Errorf("cannot replace namespace %s with Helm while its traffic group is controller-managed", info.Name)
			}
			obj, err := meta.Accessor(info.Object)
			if err != nil {
				return fmt.Errorf("read metadata for namespace %s: %w", info.Name, err)
			}
			labels := obj.GetLabels()
			if _, ok := labels[namespaceTrafficGroupLabel]; ok {
				delete(labels, namespaceTrafficGroupLabel)
				obj.SetLabels(labels)
			}
		}
	}
	return nil
}
