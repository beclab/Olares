package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const bluetoothSessionRequeueInterval = 5 * time.Second

// BluetoothSessionReconciler confirms gateway intent against Application
// grants, Pod placement and the node inventory. It never treats a Connect D-Bus
// call by itself as proof that the peripheral is connected.
type BluetoothSessionReconciler struct {
	client.Client
	Now func() time.Time
}

//+kubebuilder:rbac:groups=app.bytetrade.io,resources=bluetoothsessions,verbs=get;list;watch
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=bluetoothsessions/status,verbs=get;patch;update
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=applications,verbs=get;list;watch
//+kubebuilder:rbac:groups="",resources=nodes;pods,verbs=get;list;watch

func (r *BluetoothSessionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&appv1alpha1.BluetoothSession{}).
		Complete(r)
}

func (r *BluetoothSessionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var session appv1alpha1.BluetoothSession
	if err := r.Get(ctx, req.NamespacedName, &session); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	now := time.Now().UTC()
	if r.Now != nil {
		now = r.Now().UTC()
	}

	status, err := r.desiredBluetoothSessionStatus(ctx, &session)
	if err != nil {
		return ctrl.Result{}, err
	}
	status.ObservedGeneration = session.Generation
	if status.Phase != session.Status.Phase {
		status.LastTransitionTime = &metav1.Time{Time: now}
	} else {
		status.LastTransitionTime = session.Status.LastTransitionTime
	}
	if !bluetoothSessionStatusEqual(session.Status, status) {
		updated := session.DeepCopy()
		updated.Status = status
		if err := r.Status().Update(ctx, updated); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: bluetoothSessionRequeueInterval}, nil
}

func (r *BluetoothSessionReconciler) desiredBluetoothSessionStatus(ctx context.Context, session *appv1alpha1.BluetoothSession) (appv1alpha1.BluetoothSessionStatus, error) {
	status := appv1alpha1.BluetoothSessionStatus{Phase: appv1alpha1.BluetoothSessionPhaseRequested}
	_, attachment, err := r.bluetoothSessionGrant(ctx, session)
	if err != nil {
		return status, err
	}
	if attachment == nil {
		status.Phase = appv1alpha1.BluetoothSessionPhaseRevoked
		status.Message = "Bluetooth adapter grant is no longer active"
		return status, nil
	}

	pod, err := r.sessionPod(ctx, session)
	if err != nil {
		return status, err
	}
	if pod == nil {
		status.Phase = appv1alpha1.BluetoothSessionPhaseDisconnected
		status.Message = "session pod is not running"
		return status, nil
	}
	if pod.Spec.NodeName != attachment.Node {
		status.Phase = appv1alpha1.BluetoothSessionPhaseRevoked
		status.Message = fmt.Sprintf("session pod is on node %s, adapter grant requires %s", pod.Spec.NodeName, attachment.Node)
		return status, nil
	}
	belongs, err := r.podBelongsToWorkload(ctx, pod, session.Spec.Workload)
	if err != nil {
		return status, err
	}
	if !belongs {
		status.Phase = appv1alpha1.BluetoothSessionPhaseRevoked
		status.Message = "session pod does not belong to the granted workload"
		return status, nil
	}

	var node corev1.Node
	if err := r.Get(ctx, types.NamespacedName{Name: attachment.Node}, &node); err != nil {
		if apierrors.IsNotFound(err) {
			status.Phase = appv1alpha1.BluetoothSessionPhaseDisconnected
			status.Message = "adapter node is unavailable"
			return status, nil
		}
		return status, err
	}
	var inventory deviceinventory.Inventory
	if err := json.Unmarshal([]byte(node.Annotations[deviceinventory.Annotation]), &inventory); err != nil {
		status.Phase = appv1alpha1.BluetoothSessionPhaseDisconnected
		status.Message = "node device inventory is unavailable"
		return status, nil
	}
	parent := findBluetoothSessionPeripheral(inventory.BluetoothDevices, session.Spec.AdapterRef, session.Spec.Address)
	if parent == nil {
		status.Phase = appv1alpha1.BluetoothSessionPhaseDisconnected
		status.Message = "Bluetooth peripheral is not present in node inventory"
		return status, nil
	}
	status.PeripheralRef = parent.ResourceName
	status.Paired = parent.Paired
	status.Connected = parent.Connected
	status.ServicesResolved = parent.ServicesResolved
	status.Capabilities = authorizedBluetoothCapabilities(inventory, *parent, attachment.Permissions)
	switch {
	case parent.Connected:
		status.Phase = appv1alpha1.BluetoothSessionPhaseConnected
	case parent.Paired:
		status.Phase = appv1alpha1.BluetoothSessionPhasePaired
	default:
		status.Phase = appv1alpha1.BluetoothSessionPhaseDisconnected
	}
	return status, nil
}

func (r *BluetoothSessionReconciler) bluetoothSessionGrant(ctx context.Context, session *appv1alpha1.BluetoothSession) (*appv1alpha1.Application, *appv1alpha1.Attachment, error) {
	var applications appv1alpha1.ApplicationList
	if err := r.List(ctx, &applications); err != nil {
		return nil, nil, err
	}
	for i := range applications.Items {
		application := &applications.Items[i]
		if application.Spec.Namespace != session.Namespace || application.Spec.Name != session.Spec.AppName || application.Spec.Owner != session.Spec.Owner {
			continue
		}
		for j := range application.Spec.Attachments {
			attachment := &application.Spec.Attachments[j]
			if attachment.Workload == session.Spec.Workload && attachment.Type == "device.bluetooth" && attachment.Ref == session.Spec.AdapterRef {
				return application, attachment, nil
			}
		}
		return application, nil, nil
	}
	return nil, nil, nil
}

func (r *BluetoothSessionReconciler) sessionPod(ctx context.Context, session *appv1alpha1.BluetoothSession) (*corev1.Pod, error) {
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(session.Namespace)); err != nil {
		return nil, err
	}
	for i := range pods.Items {
		if pods.Items[i].UID == session.Spec.PodUID {
			return &pods.Items[i], nil
		}
	}
	return nil, nil
}

func (r *BluetoothSessionReconciler) podBelongsToWorkload(ctx context.Context, pod *corev1.Pod, workload string) (bool, error) {
	for _, owner := range pod.OwnerReferences {
		switch owner.Kind {
		case "StatefulSet", "Deployment":
			if owner.Name == workload {
				return true, nil
			}
		case "ReplicaSet":
			var replicaSet appsv1.ReplicaSet
			if err := r.Get(ctx, types.NamespacedName{Namespace: pod.Namespace, Name: owner.Name}, &replicaSet); err != nil {
				if apierrors.IsNotFound(err) {
					return false, nil
				}
				return false, err
			}
			for _, replicaSetOwner := range replicaSet.OwnerReferences {
				if replicaSetOwner.Kind == "Deployment" && replicaSetOwner.Name == workload {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func findBluetoothSessionPeripheral(items []deviceinventory.Item, adapterRef, address string) *deviceinventory.Item {
	address = normalizeSessionAddress(address)
	for i := range items {
		if items[i].AdapterRef == adapterRef && normalizeSessionAddress(items[i].Address) == address {
			return &items[i]
		}
	}
	return nil
}

func authorizedBluetoothCapabilities(inventory deviceinventory.Inventory, parent deviceinventory.Item, permissions []string) []appv1alpha1.BluetoothCapabilityStatus {
	grants := make(map[string]struct{}, len(permissions))
	for _, permission := range permissions {
		grants[permission] = struct{}{}
	}
	result := make([]appv1alpha1.BluetoothCapabilityStatus, 0)
	for _, item := range inventory.Audio {
		if item.Transport != "bluetooth" || item.ParentRef != parent.ResourceName {
			continue
		}
		for _, direction := range item.Directions {
			permission := "audio." + direction
			if _, allowed := grants[permission]; !allowed {
				continue
			}
			result = append(result, appv1alpha1.BluetoothCapabilityStatus{
				Type: "device.audio", Direction: direction, Ref: item.ResourceName, State: bluetoothCapabilityState(item),
			})
		}
	}
	if _, allowed := grants[appv1alpha1.AttachmentPermissionGamepadInput]; allowed {
		for _, item := range inventory.Gamepad {
			if item.Transport == "bluetooth" && item.ParentRef == parent.ResourceName {
				result = append(result, appv1alpha1.BluetoothCapabilityStatus{
					Type: "device.gamepad", Direction: "input", Ref: item.ResourceName, State: bluetoothCapabilityState(item),
				})
			}
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Type != result[j].Type {
			return result[i].Type < result[j].Type
		}
		if result[i].Ref != result[j].Ref {
			return result[i].Ref < result[j].Ref
		}
		return result[i].Direction < result[j].Direction
	})
	return result
}

func bluetoothCapabilityState(item deviceinventory.Item) appv1alpha1.BluetoothCapabilityState {
	if item.Online && item.Selectable {
		return appv1alpha1.BluetoothCapabilityStateReady
	}
	if !item.Online {
		return appv1alpha1.BluetoothCapabilityStateOffline
	}
	return appv1alpha1.BluetoothCapabilityStateUnavailable
}

func normalizeSessionAddress(address string) string {
	return strings.ToUpper(strings.TrimSpace(address))
}

func bluetoothSessionStatusEqual(a, b appv1alpha1.BluetoothSessionStatus) bool {
	aData, _ := json.Marshal(a)
	bData, _ := json.Marshal(b)
	return string(aData) == string(bData)
}
