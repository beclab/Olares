package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceaccess"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// DeviceAccessGrantReconciler derives one node-local grant for every running
// Pod with an active Bluetooth audio attachment.
type DeviceAccessGrantReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

//+kubebuilder:rbac:groups=app.bytetrade.io,resources=deviceaccessgrants,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=deviceaccessgrants/status,verbs=get;patch;update
//+kubebuilder:rbac:groups=app.bytetrade.io,resources=applications;bluetoothsessions,verbs=get;list;watch
//+kubebuilder:rbac:groups="",resources=nodes;pods,verbs=get;list;watch
//+kubebuilder:rbac:groups=apps,resources=replicasets,verbs=get;list;watch

func (r *DeviceAccessGrantReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Scheme == nil {
		r.Scheme = mgr.GetScheme()
	}
	if err := registerDeviceAccessIndexes(mgr); err != nil {
		return err
	}
	// Only Pods with the BlueZ gateway can hold a grant; grants of other Pods
	// never exist, so the rest of the cluster's Pods are not reconciled.
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Pod{}, builder.WithPredicates(gatewayPodPredicate)).
		Owns(&appv1alpha1.DeviceAccessGrant{}).
		Watches(&appv1alpha1.Application{}, handler.EnqueueRequestsFromMapFunc(r.requestsForApplication), builder.WithPredicates(bluetoothApplicationPredicate)).
		Watches(&appv1alpha1.BluetoothSession{}, handler.EnqueueRequestsFromMapFunc(r.requestsForSession)).
		Watches(&corev1.Node{}, handler.EnqueueRequestsFromMapFunc(r.requestsForNode), builder.WithPredicates(nodeInventoryPredicate)).
		Complete(r)
}

func (r *DeviceAccessGrantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var pod corev1.Pod
	if err := r.Get(ctx, req.NamespacedName, &pod); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if pod.DeletionTimestamp != nil || pod.Spec.NodeName == "" || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return ctrl.Result{}, r.deletePodGrants(ctx, &pod, "")
	}

	workload, err := r.deviceAccessPodWorkload(ctx, &pod)
	if err != nil {
		return ctrl.Result{}, err
	}
	if workload == "" {
		return ctrl.Result{}, r.deletePodGrants(ctx, &pod, "")
	}

	applications, err := applicationsInNamespace(ctx, r.Client, pod.Namespace)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("list applications: %w", err)
	}
	application, attachments := deviceaccess.FindBluetoothAudioGrant(applications, pod.Namespace, pod.Spec.NodeName, workload)
	if application == nil {
		return ctrl.Result{}, r.deletePodGrants(ctx, &pod, "")
	}

	var node corev1.Node
	if err := r.Get(ctx, types.NamespacedName{Name: pod.Spec.NodeName}, &node); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.deletePodGrants(ctx, &pod, "")
		}
		return ctrl.Result{}, fmt.Errorf("get device node: %w", err)
	}
	var inventory deviceinventory.Inventory
	if err := json.Unmarshal([]byte(node.Annotations[deviceinventory.Annotation]), &inventory); err != nil {
		return ctrl.Result{}, r.deletePodGrants(ctx, &pod, "")
	}

	var sessions appv1alpha1.BluetoothSessionList
	if err := r.List(ctx, &sessions, client.InNamespace(pod.Namespace)); err != nil {
		return ctrl.Result{}, fmt.Errorf("list Bluetooth sessions: %w", err)
	}
	desiredSpec := deviceaccess.BuildGrantSpec(&pod, workload, application, attachments, sessions.Items, inventory)
	if len(desiredSpec.Adapters) == 0 {
		return ctrl.Result{}, r.deletePodGrants(ctx, &pod, "")
	}

	name := DeviceAccessGrantName(application, workload, pod.UID)
	key := types.NamespacedName{Namespace: pod.Namespace, Name: name}
	var grant appv1alpha1.DeviceAccessGrant
	err = r.Get(ctx, key, &grant)
	if apierrors.IsNotFound(err) {
		grant = appv1alpha1.DeviceAccessGrant{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: pod.Namespace},
			Spec:       desiredSpec,
		}
		setDeviceAccessGrantLabels(&grant, desiredSpec)
		if err := controllerutil.SetControllerReference(&pod, &grant, r.Scheme); err != nil {
			return ctrl.Result{}, fmt.Errorf("set grant owner: %w", err)
		}
		if err := r.Create(ctx, &grant); err != nil {
			return ctrl.Result{}, fmt.Errorf("create device access grant: %w", err)
		}
		return ctrl.Result{Requeue: true}, nil
	}
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("get device access grant: %w", err)
	}

	updated := false
	if !apiequality.Semantic.DeepEqual(grant.Spec, desiredSpec) {
		grant.Spec = desiredSpec
		updated = true
	}
	wantedLabels := deviceAccessGrantLabels(desiredSpec)
	for key, value := range wantedLabels {
		if grant.Labels == nil || grant.Labels[key] != value {
			if grant.Labels == nil {
				grant.Labels = make(map[string]string)
			}
			grant.Labels[key] = value
			updated = true
		}
	}
	if updated {
		if err := r.Update(ctx, &grant); err != nil {
			return ctrl.Result{}, fmt.Errorf("update device access grant: %w", err)
		}
		return ctrl.Result{Requeue: true}, nil
	}
	// A Pod keeps exactly one grant. A grant named for an earlier Application
	// UID was computed from that Application and may carry dropped
	// permissions; it is removed only once its replacement is current, so the
	// Pod never passes through a moment without a grant.
	if err := r.deletePodGrants(ctx, &pod, name); err != nil {
		return ctrl.Result{}, err
	}

	status := grant.Status.DeepCopy()
	status.ObservedGeneration = grant.Generation
	meta.SetStatusCondition(&status.Conditions, metav1.Condition{
		Type: "Ready", Status: metav1.ConditionTrue, Reason: "Computed",
		Message:            "Grant reflects the current Pod, attachment, session and node inventory",
		ObservedGeneration: grant.Generation,
	})
	if !apiequality.Semantic.DeepEqual(grant.Status, *status) {
		grant.Status = *status
		if err := r.Status().Update(ctx, &grant); err != nil {
			return ctrl.Result{}, fmt.Errorf("update device access grant status: %w", err)
		}
	}
	return ctrl.Result{}, nil
}

// deletePodGrants deletes the Pod's grants except the one named keep.
func (r *DeviceAccessGrantReconciler) deletePodGrants(ctx context.Context, pod *corev1.Pod, keep string) error {
	if pod.UID == "" {
		return nil
	}
	var grants appv1alpha1.DeviceAccessGrantList
	if err := r.List(ctx, &grants, client.InNamespace(pod.Namespace), client.MatchingLabels{
		deviceaccess.PodUIDLabel: deviceaccess.SafeLabelValue(string(pod.UID)),
	}); err != nil {
		return fmt.Errorf("list obsolete device access grants: %w", err)
	}
	for i := range grants.Items {
		if grants.Items[i].Name == keep {
			continue
		}
		if err := r.Delete(ctx, &grants.Items[i]); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete obsolete device access grant %s: %w", grants.Items[i].Name, err)
		}
	}
	return nil
}

func (r *DeviceAccessGrantReconciler) deviceAccessPodWorkload(ctx context.Context, pod *corev1.Pod) (string, error) {
	for _, owner := range pod.OwnerReferences {
		switch owner.Kind {
		case "StatefulSet", "Deployment":
			return owner.Name, nil
		case "ReplicaSet":
			var replicaSet appsv1.ReplicaSet
			if err := r.Get(ctx, types.NamespacedName{Namespace: pod.Namespace, Name: owner.Name}, &replicaSet); err != nil {
				if apierrors.IsNotFound(err) {
					return "", nil
				}
				return "", fmt.Errorf("get ReplicaSet owner: %w", err)
			}
			for _, replicaSetOwner := range replicaSet.OwnerReferences {
				if replicaSetOwner.Kind == "Deployment" {
					return replicaSetOwner.Name, nil
				}
			}
		}
	}
	return "", nil
}

func (r *DeviceAccessGrantReconciler) requestsForApplication(ctx context.Context, object client.Object) []reconcile.Request {
	application := object.(*appv1alpha1.Application)
	if application.Spec.Namespace == "" {
		return nil
	}
	pods, err := gatewayPodsIn(ctx, r.Client, client.InNamespace(application.Spec.Namespace))
	if err != nil {
		return nil
	}
	return podRequests(pods)
}

func (r *DeviceAccessGrantReconciler) requestsForSession(ctx context.Context, object client.Object) []reconcile.Request {
	pods, err := gatewayPodsIn(ctx, r.Client, client.InNamespace(object.GetNamespace()))
	if err != nil {
		return nil
	}
	return podRequests(pods)
}

func (r *DeviceAccessGrantReconciler) requestsForNode(ctx context.Context, object client.Object) []reconcile.Request {
	pods, err := gatewayPodsIn(ctx, r.Client, client.MatchingFields{deviceAccessPodNodeIndex: object.GetName()})
	if err != nil {
		return nil
	}
	return podRequests(pods)
}

func podRequests(pods []corev1.Pod) []reconcile.Request {
	requests := make([]reconcile.Request, 0, len(pods))
	for i := range pods {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&pods[i])})
	}
	sort.Slice(requests, func(i, j int) bool {
		if requests[i].Namespace != requests[j].Namespace {
			return requests[i].Namespace < requests[j].Namespace
		}
		return requests[i].Name < requests[j].Name
	})
	return requests
}

func DeviceAccessGrantName(application *appv1alpha1.Application, workload string, podUID types.UID) string {
	applicationID := string(application.UID)
	if applicationID == "" {
		applicationID = application.Spec.Namespace + "/" + application.Spec.Name
	}
	digest := sha256.Sum256([]byte(applicationID + "\x00" + workload + "\x00" + string(podUID)))
	return "dag-" + hex.EncodeToString(digest[:16])
}

func setDeviceAccessGrantLabels(grant *appv1alpha1.DeviceAccessGrant, spec appv1alpha1.DeviceAccessGrantSpec) {
	grant.Labels = deviceAccessGrantLabels(spec)
}

func deviceAccessGrantLabels(spec appv1alpha1.DeviceAccessGrantSpec) map[string]string {
	return map[string]string{
		deviceaccess.NodeLabel:     deviceaccess.SafeLabelValue(spec.Node),
		deviceaccess.WorkloadLabel: deviceaccess.SafeLabelValue(spec.Workload),
		deviceaccess.PodUIDLabel:   deviceaccess.SafeLabelValue(string(spec.PodUID)),
	}
}
