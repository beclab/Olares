package routecontrol

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
)

// ensureSharedNamespaceLinkerdInject toggles linkerd.io/inject on a shared
// workload namespace when its SRR enters or leaves gateway mode.
func ensureSharedNamespaceLinkerdInject(ctx context.Context, c client.Client, namespace string, enable bool) error {
	if namespace == "" {
		return nil
	}
	var ns corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: namespace}, &ns); err != nil {
		if apierrors.IsNotFound(err) {
			klog.V(2).Infof("mesh-xport: skip inject on ns %q: not found", namespace)
			return nil
		}
		klog.Errorf("mesh-xport: get ns %s failed: %v", namespace, err)
		return err
	}
	if !isSharedWorkloadNamespace(&ns) {
		klog.V(2).Infof("mesh-xport: skip inject on ns %q: missing %s=true",
			namespace, security.NamespaceSharedLabel)
		return nil
	}
	desired := mesh.LinkerdInjectEnabled
	if !enable {
		desired = mesh.LinkerdInjectDisabled
	}
	if ns.Annotations[mesh.LinkerdInjectAnnotation] == desired {
		return nil
	}
	if ns.Annotations == nil {
		ns.Annotations = map[string]string{}
	}
	ns.Annotations[mesh.LinkerdInjectAnnotation] = desired
	if err := c.Update(ctx, &ns); err != nil {
		klog.Errorf("mesh-xport: update inject on ns %s failed: %v", namespace, err)
		return err
	}
	klog.Infof("mesh-xport: ns=%s linkerd.io/inject=%s", namespace, desired)
	return nil
}

func isSharedWorkloadNamespace(ns *corev1.Namespace) bool {
	if ns == nil {
		return false
	}
	return ns.Labels[security.NamespaceSharedLabel] == "true"
}

func isSharedNamespaceByName(ctx context.Context, c client.Client, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	var ns corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: name}, &ns); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return isSharedWorkloadNamespace(&ns), nil
}
