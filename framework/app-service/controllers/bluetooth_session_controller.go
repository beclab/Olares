package controllers

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	bluetoothSessionResyncInterval = 5 * time.Minute
	bluetoothSessionResyncJitter   = 0.2
)

// BluetoothSessionReconciler confirms gateway intent against Application
// grants, Pod placement and the node inventory. It never treats a Connect D-Bus
// call by itself as proof that the peripheral is connected.
//
// The status is a pure function of the session, its Application, the gateway
// Pods and their grants, and the attachment node's inventory. Each of those is
// watched, so reconciliation is event driven; the jittered resync only bounds
// how long a missed event can leave the status stale.
type BluetoothSessionReconciler struct {
	client.Client
	Now func() time.Time
}

//+kubebuilder:rbac:groups=app.bytetrade.io,resources=bluetoothsessions,verbs=get;list;watch;patch;update
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=bluetoothsessions/status,verbs=get;patch;update
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=applications,verbs=get;list;watch
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=deviceaccessgrants,verbs=get;list;watch
//+kubebuilder:rbac:groups="",resources=nodes;pods,verbs=get;list;watch

func (r *BluetoothSessionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := registerDeviceAccessIndexes(mgr); err != nil {
		return err
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&appv1alpha1.BluetoothSession{}).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(r.requestsForPod), builder.WithPredicates(gatewayPodPredicate)).
		Watches(&appv1alpha1.DeviceAccessGrant{}, handler.EnqueueRequestsFromMapFunc(r.requestsForGrant), builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(&appv1alpha1.Application{}, handler.EnqueueRequestsFromMapFunc(r.requestsForApplication), builder.WithPredicates(bluetoothApplicationPredicate)).
		Watches(&corev1.Node{}, handler.EnqueueRequestsFromMapFunc(r.requestsForNode), builder.WithPredicates(nodeInventoryPredicate)).
		Complete(r)
}

func (r *BluetoothSessionReconciler) requestsForPod(ctx context.Context, object client.Object) []reconcile.Request {
	return r.sessionRequests(ctx, object.GetNamespace(), func(*appv1alpha1.BluetoothSession) bool { return true })
}

func (r *BluetoothSessionReconciler) requestsForGrant(ctx context.Context, object client.Object) []reconcile.Request {
	grant := object.(*appv1alpha1.DeviceAccessGrant)
	return r.sessionRequests(ctx, grant.Namespace, func(session *appv1alpha1.BluetoothSession) bool {
		return session.Spec.Workload == grant.Spec.Workload
	})
}

func (r *BluetoothSessionReconciler) requestsForApplication(ctx context.Context, object client.Object) []reconcile.Request {
	application := object.(*appv1alpha1.Application)
	return r.sessionRequests(ctx, application.Spec.Namespace, func(session *appv1alpha1.BluetoothSession) bool {
		return session.Spec.AppName == application.Spec.Name && session.Spec.Owner == application.Spec.Owner
	})
}

// requestsForNode maps an inventory change to the sessions of Applications
// with a Bluetooth attachment on that node.
func (r *BluetoothSessionReconciler) requestsForNode(ctx context.Context, object client.Object) []reconcile.Request {
	var applications appv1alpha1.ApplicationList
	if err := r.List(ctx, &applications, client.MatchingFields{deviceAccessApplicationBluetoothOn: object.GetName()}); err != nil {
		return nil
	}
	var requests []reconcile.Request
	for i := range applications.Items {
		requests = append(requests, r.requestsForApplication(ctx, &applications.Items[i])...)
	}
	return requests
}

func (r *BluetoothSessionReconciler) sessionRequests(ctx context.Context, namespace string, match func(*appv1alpha1.BluetoothSession) bool) []reconcile.Request {
	if namespace == "" {
		return nil
	}
	var sessions appv1alpha1.BluetoothSessionList
	if err := r.List(ctx, &sessions, client.InNamespace(namespace)); err != nil {
		return nil
	}
	requests := make([]reconcile.Request, 0, len(sessions.Items))
	for i := range sessions.Items {
		if match(&sessions.Items[i]) {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&sessions.Items[i])})
		}
	}
	sort.Slice(requests, func(i, j int) bool { return requests[i].Name < requests[j].Name })
	return requests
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

	status, err := r.desiredBluetoothSessionStatus(ctx, &session, now)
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
	return ctrl.Result{RequeueAfter: wait.Jitter(bluetoothSessionResyncInterval, bluetoothSessionResyncJitter)}, nil
}

func (r *BluetoothSessionReconciler) desiredBluetoothSessionStatus(ctx context.Context, session *appv1alpha1.BluetoothSession, now time.Time) (appv1alpha1.BluetoothSessionStatus, error) {
	status := appv1alpha1.BluetoothSessionStatus{
		Phase: appv1alpha1.BluetoothSessionPhaseRequested, HolderEpoch: session.Status.HolderEpoch,
	}
	application, attachment, err := r.bluetoothSessionGrant(ctx, session)
	if err != nil {
		return status, err
	}
	if attachment == nil {
		status.Phase = appv1alpha1.BluetoothSessionPhaseRevoked
		status.Message = "Bluetooth adapter grant is no longer active"
		return status, nil
	}

	status.Holder, status.HolderEpoch, status.Message, err = r.desiredBluetoothSessionHolder(ctx, session, application, attachment, now)
	if err != nil {
		return status, err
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

type bluetoothSessionHolderCandidate struct {
	pod   *corev1.Pod
	grant *appv1alpha1.DeviceAccessGrant
}

func (r *BluetoothSessionReconciler) desiredBluetoothSessionHolder(
	ctx context.Context,
	session *appv1alpha1.BluetoothSession,
	application *appv1alpha1.Application,
	attachment *appv1alpha1.Attachment,
	now time.Time,
) (*appv1alpha1.BluetoothSessionHolderStatus, int64, string, error) {
	candidates, err := r.bluetoothSessionHolderCandidates(ctx, session, application, attachment)
	if err != nil {
		return nil, session.Status.HolderEpoch, "", err
	}

	var selected *bluetoothSessionHolderCandidate
	if requestedUID := types.UID(session.Annotations[deviceaccess.SessionEventPodUIDAnnotation]); requestedUID != "" {
		selected = candidates[requestedUID]
	}
	if selected == nil && session.Status.Holder != nil {
		selected = candidates[session.Status.Holder.PodUID]
	}
	if selected == nil && len(candidates) == 1 {
		for _, candidate := range candidates {
			selected = candidate
		}
	}
	if selected == nil {
		message := "waiting for an eligible workload Pod"
		if len(candidates) > 1 {
			message = "multiple workload Pods are eligible; waiting for an explicit session holder"
		}
		return nil, session.Status.HolderEpoch, message, nil
	}

	epoch := session.Status.HolderEpoch
	acquiredAt := &metav1.Time{Time: now}
	if session.Status.Holder != nil && session.Status.Holder.PodUID == selected.pod.UID {
		acquiredAt = session.Status.Holder.AcquiredAt
		if acquiredAt == nil {
			acquiredAt = &metav1.Time{Time: now}
		}
	} else {
		epoch++
		if epoch < 1 {
			epoch = 1
		}
	}
	return &appv1alpha1.BluetoothSessionHolderStatus{
		PodName: selected.pod.Name, PodUID: selected.pod.UID, Node: selected.pod.Spec.NodeName,
		GrantRef: selected.grant.Name, AcquiredAt: acquiredAt,
	}, epoch, "", nil
}

func (r *BluetoothSessionReconciler) bluetoothSessionHolderCandidates(
	ctx context.Context,
	session *appv1alpha1.BluetoothSession,
	application *appv1alpha1.Application,
	attachment *appv1alpha1.Attachment,
) (map[types.UID]*bluetoothSessionHolderCandidate, error) {
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(session.Namespace)); err != nil {
		return nil, err
	}
	podsByUID := make(map[types.UID]*corev1.Pod, len(pods.Items))
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.UID == "" || pod.DeletionTimestamp != nil || pod.Spec.NodeName != attachment.Node || pod.Status.Phase != corev1.PodRunning || !podReady(pod) {
			continue
		}
		podsByUID[pod.UID] = pod
	}

	var grants appv1alpha1.DeviceAccessGrantList
	if err := r.List(ctx, &grants, client.InNamespace(session.Namespace)); err != nil {
		return nil, err
	}
	result := make(map[types.UID]*bluetoothSessionHolderCandidate)
	for i := range grants.Items {
		grant := &grants.Items[i]
		pod := podsByUID[grant.Spec.PodUID]
		if pod == nil || grant.Spec.Owner != application.Spec.Owner || grant.Spec.AppName != application.Spec.Name ||
			grant.Spec.Workload != session.Spec.Workload || grant.Spec.Node != attachment.Node || !grantIncludesAdapter(grant, session.Spec.AdapterRef) {
			continue
		}
		result[pod.UID] = &bluetoothSessionHolderCandidate{pod: pod, grant: grant}
	}
	return result, nil
}

func podReady(pod *corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func grantIncludesAdapter(grant *appv1alpha1.DeviceAccessGrant, adapterRef string) bool {
	for _, adapter := range grant.Spec.Adapters {
		if adapter.Ref == adapterRef {
			return true
		}
	}
	return false
}

func (r *BluetoothSessionReconciler) bluetoothSessionGrant(ctx context.Context, session *appv1alpha1.BluetoothSession) (*appv1alpha1.Application, *appv1alpha1.Attachment, error) {
	applications, err := applicationsInNamespace(ctx, r.Client, session.Namespace)
	if err != nil {
		return nil, nil, err
	}
	for i := range applications {
		application := &applications[i]
		if application.Spec.Name != session.Spec.AppName || application.Spec.Owner != session.Spec.Owner {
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
