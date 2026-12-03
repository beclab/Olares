package gateway

import (
	"context"
	"fmt"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// NamespaceSharedLabel identifies shared v2 chart namespaces.
const NamespaceSharedLabel = constants.NamespaceSharedLabel

// SharedReceiverApplication returns the installer-recorded application for a
// v2 shared chart. Multiple users may install the same application.
func SharedReceiverApplication(ns *corev1.Namespace) string {
	if ns.DeletionTimestamp != nil || ns.Labels[constants.NamespaceSharedLabel] != "true" ||
		!strings.HasSuffix(ns.Name, "-shared") || strings.HasPrefix(ns.Name, "user-space-") || strings.HasPrefix(ns.Name, "user-system-") {
		return ""
	}
	return ns.Labels[constants.ApplicationNameLabel]
}

// ResolveSharedEntranceService prefers the application's local Service. A
// cross-namespace backend must belong to one of its installed shared charts.
func ResolveSharedEntranceService(ctx context.Context, c client.Client, app *appv1alpha1.Application, serviceName string) (*corev1.Service, error) {
	if app == nil || app.Spec.Namespace == "" || app.Spec.Name == "" {
		return nil, fmt.Errorf("application name or namespace is empty")
	}
	if serviceName == "" {
		return nil, fmt.Errorf("shared entrance service name is empty")
	}

	svc := &corev1.Service{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: app.Spec.Namespace, Name: serviceName}, svc); err == nil {
		return svc, nil
	} else if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("get backing service %s/%s: %w", app.Spec.Namespace, serviceName, err)
	}

	var nsList corev1.NamespaceList
	if err := c.List(ctx, &nsList, client.MatchingLabels{constants.NamespaceSharedLabel: "true", constants.ApplicationNameLabel: app.Spec.Name}); err != nil {
		return nil, fmt.Errorf("list shared namespaces: %w", err)
	}
	var found *corev1.Service
	for i := range nsList.Items {
		if SharedReceiverApplication(&nsList.Items[i]) != app.Spec.Name {
			continue
		}
		ns := nsList.Items[i].Name
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: serviceName}, svc); err == nil {
			if found != nil {
				return nil, fmt.Errorf("shared Service %q is ambiguous", serviceName)
			}
			found = svc.DeepCopy()
		} else if !apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("get backing service %s/%s: %w", ns, serviceName, err)
		}
	}
	if found != nil {
		return found, nil
	}
	return nil, fmt.Errorf("backing service %q not found in %s or the shared charts of %s",
		serviceName, app.Spec.Namespace, app.Spec.Name)
}
