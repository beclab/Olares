package controllers

import (
	"context"
	"fmt"
	"sync"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

// Field indexes shared by the DeviceAccessGrant and BluetoothSession
// controllers. Application lookups go through the namespace index instead of
// listing every Application on each reconcile.
const (
	deviceAccessPodNodeIndex           = "device-access.spec.nodeName"
	deviceAccessApplicationNamespace   = "device-access.application.spec.namespace"
	deviceAccessApplicationBluetoothOn = "device-access.application.bluetooth.node"
)

var deviceAccessIndexes = struct {
	sync.Mutex
	registered map[ctrl.Manager]bool
}{registered: map[ctrl.Manager]bool{}}

// registerDeviceAccessIndexes is safe to call from both controllers; the
// cache rejects registering the same index twice.
func registerDeviceAccessIndexes(mgr ctrl.Manager) error {
	deviceAccessIndexes.Lock()
	defer deviceAccessIndexes.Unlock()
	if deviceAccessIndexes.registered[mgr] {
		return nil
	}
	indexer := mgr.GetFieldIndexer()
	ctx := context.Background()
	if err := indexer.IndexField(ctx, &corev1.Pod{}, deviceAccessPodNodeIndex, indexPodNode); err != nil {
		return fmt.Errorf("index Pods by node: %w", err)
	}
	if err := indexer.IndexField(ctx, &appv1alpha1.Application{}, deviceAccessApplicationNamespace, indexApplicationNamespace); err != nil {
		return fmt.Errorf("index Applications by namespace: %w", err)
	}
	if err := indexer.IndexField(ctx, &appv1alpha1.Application{}, deviceAccessApplicationBluetoothOn, indexApplicationBluetoothNodes); err != nil {
		return fmt.Errorf("index Applications by Bluetooth node: %w", err)
	}
	deviceAccessIndexes.registered[mgr] = true
	return nil
}

func indexPodNode(object client.Object) []string {
	pod := object.(*corev1.Pod)
	if pod.Spec.NodeName == "" {
		return nil
	}
	return []string{pod.Spec.NodeName}
}

func indexApplicationNamespace(object client.Object) []string {
	application := object.(*appv1alpha1.Application)
	if application.Spec.Namespace == "" {
		return nil
	}
	return []string{application.Spec.Namespace}
}

func indexApplicationBluetoothNodes(object client.Object) []string {
	application := object.(*appv1alpha1.Application)
	var nodes []string
	for _, attachment := range application.Spec.Attachments {
		if attachment.Type == "device.bluetooth" && attachment.Node != "" && !containsString(nodes, attachment.Node) {
			nodes = append(nodes, attachment.Node)
		}
	}
	return nodes
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func applicationHasBluetooth(application *appv1alpha1.Application) bool {
	for _, attachment := range application.Spec.Attachments {
		if attachment.Type == "device.bluetooth" {
			return true
		}
	}
	return false
}

// gatewayPodPredicate passes Pods with the BlueZ gateway sidecar, and of
// their updates only those that change grant or holder eligibility.
var gatewayPodPredicate = predicate.Funcs{
	CreateFunc: func(e event.CreateEvent) bool { return isGatewayPod(e.Object) },
	DeleteFunc: func(e event.DeleteEvent) bool { return isGatewayPod(e.Object) },
	GenericFunc: func(e event.GenericEvent) bool {
		return isGatewayPod(e.Object)
	},
	UpdateFunc: func(e event.UpdateEvent) bool {
		oldPod, oldOK := e.ObjectOld.(*corev1.Pod)
		newPod, newOK := e.ObjectNew.(*corev1.Pod)
		if !oldOK || !newOK || !deviceaccess.HasGateway(newPod) {
			return false
		}
		return oldPod.Spec.NodeName != newPod.Spec.NodeName ||
			oldPod.Status.Phase != newPod.Status.Phase ||
			podReady(oldPod) != podReady(newPod) ||
			(oldPod.DeletionTimestamp == nil) != (newPod.DeletionTimestamp == nil)
	},
}

func isGatewayPod(object client.Object) bool {
	pod, ok := object.(*corev1.Pod)
	return ok && deviceaccess.HasGateway(pod)
}

// nodeInventoryPredicate ignores the frequent Node status heartbeats and
// passes only changes of the device inventory annotation.
var nodeInventoryPredicate = predicate.Funcs{
	UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetAnnotations()[deviceinventory.Annotation] != e.ObjectNew.GetAnnotations()[deviceinventory.Annotation]
	},
}

// bluetoothApplicationPredicate passes spec changes of Applications that have,
// or had, a Bluetooth attachment. Application status updates are ignored.
var bluetoothApplicationPredicate = predicate.Funcs{
	CreateFunc: func(e event.CreateEvent) bool { return isBluetoothApplication(e.Object) },
	DeleteFunc: func(e event.DeleteEvent) bool { return isBluetoothApplication(e.Object) },
	GenericFunc: func(e event.GenericEvent) bool {
		return isBluetoothApplication(e.Object)
	},
	UpdateFunc: func(e event.UpdateEvent) bool {
		if e.ObjectOld.GetGeneration() == e.ObjectNew.GetGeneration() {
			return false
		}
		return isBluetoothApplication(e.ObjectOld) || isBluetoothApplication(e.ObjectNew)
	},
}

func isBluetoothApplication(object client.Object) bool {
	application, ok := object.(*appv1alpha1.Application)
	return ok && applicationHasBluetooth(application)
}

// gatewayPodsIn lists the gateway Pods matching opts.
func gatewayPodsIn(ctx context.Context, c client.Client, opts ...client.ListOption) ([]corev1.Pod, error) {
	var pods corev1.PodList
	if err := c.List(ctx, &pods, opts...); err != nil {
		return nil, err
	}
	result := pods.Items[:0]
	for i := range pods.Items {
		if deviceaccess.HasGateway(&pods.Items[i]) {
			result = append(result, pods.Items[i])
		}
	}
	return result, nil
}

func applicationsInNamespace(ctx context.Context, c client.Client, namespace string) ([]appv1alpha1.Application, error) {
	var applications appv1alpha1.ApplicationList
	if err := c.List(ctx, &applications, client.MatchingFields{deviceAccessApplicationNamespace: namespace}); err != nil {
		return nil, err
	}
	return applications.Items, nil
}
