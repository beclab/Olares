package hostruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
)

const reconcileInterval = 3 * time.Second

type Controller struct {
	Node     string
	PipeWire string
	Kube     client.Client
	Log      *slog.Logger
}

func (controller *Controller) Run(ctx context.Context) error {
	lock, err := lockRoot(bluetoothaudio.HostDirectory)
	if err != nil {
		return err
	}
	defer lock.Close()
	backend := backend{root: bluetoothaudio.HostDirectory, remote: controller.PipeWire, stderr: os.Stderr}
	active := make(map[string]*listener)
	defer func() {
		controller.withdrawAll(active)
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var node corev1.Node
		if err := controller.Kube.Get(cleanup, client.ObjectKey{Name: controller.Node}, &node); err == nil {
			if err := controller.clearReport(cleanup, &node); err != nil {
				controller.Log.Warn("Could not remove Bluetooth audio inventory", "node", controller.Node, "error", err)
			}
		}
	}()
	ticker := time.NewTicker(reconcileInterval)
	defer ticker.Stop()

	ready := false
	var lastError string
	for {
		err := controller.reconcile(ctx, backend, active, &ready)
		var message string
		if err != nil {
			message = err.Error()
		}
		if message != lastError {
			if err != nil {
				controller.Log.Warn("Bluetooth audio reconciliation failed", "node", controller.Node, "error", err)
			} else {
				controller.Log.Info("Bluetooth audio reconciliation recovered", "node", controller.Node)
			}
			lastError = message
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (controller *Controller) reconcile(ctx context.Context, backend backend, active map[string]*listener, ready *bool) error {
	var inventoryNode corev1.Node
	if err := controller.Kube.Get(ctx, client.ObjectKey{Name: controller.Node}, &inventoryNode); err != nil {
		controller.withdrawAll(active)
		return fmt.Errorf("get node for Bluetooth audio inventory: %w", err)
	}
	if inventoryNode.Labels[bluetoothaudio.EnabledNodeLabel] != bluetoothaudio.EnabledNodeValue {
		controller.withdrawAll(active)
		*ready = false
		return controller.clearReport(ctx, &inventoryNode)
	}
	var pods corev1.PodList
	if err := controller.Kube.List(ctx, &pods, client.MatchingFields{"spec.nodeName": controller.Node}); err != nil {
		controller.withdrawAll(active)
		return fmt.Errorf("list local workload pods: %w", err)
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Spec.NodeName == controller.Node && legacyBlueZPod(pod) {
			controller.withdrawAll(active)
			if err := controller.clearReport(ctx, &inventoryNode); err != nil {
				return err
			}
			return fmt.Errorf("isolated Bluetooth audio is unavailable while legacy BlueZ proxy %s/%s is active", pod.Namespace, pod.Name)
		}
	}
	if !*ready {
		test, err := backend.open(ctx, probeScope(), false)
		if err != nil {
			controller.withdrawAll(active)
			return err
		}
		test.close()
		*ready = true
		controller.Log.Info("WirePlumber isolation policy verified", "node", controller.Node)
	}
	graph, err := backend.graph(ctx, controller.PipeWire)
	if err != nil {
		*ready = false
		controller.withdrawAll(active)
		return err
	}
	inventory := graph.inventory(controller.Node, adapterRefs(inventoryNode.Annotations[deviceinventory.Annotation]), time.Now())
	if err := controller.report(ctx, &inventoryNode, inventory.report); err != nil {
		controller.withdrawAll(active)
		return err
	}

	grants, err := controller.grants(ctx, pods.Items)
	if err != nil {
		controller.withdrawAll(active)
		return err
	}
	desired := make(map[string]scope)
	for _, grant := range grants {
		permission, err := inventory.scope(grant)
		if err == nil {
			desired[permission.id] = permission
		}
	}
	for id, entry := range active {
		if grant, wanted := desired[id]; !wanted || !entry.alive() || entry.grant != grant.metadata() {
			controller.withdraw(active, id)
		}
	}
	// Revoke stale connections before the potentially slower native probes.
	var firstError error
	ids := make([]string, 0, len(desired))
	for id := range desired {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		permission := desired[id]
		if err := backend.publishDeviceState(permission, graph); err != nil {
			if firstError == nil {
				firstError = fmt.Errorf("update device state for %.12s: %w", id, err)
			}
			if active[id] != nil {
				controller.withdraw(active, id)
			}
			continue
		}
		if active[id] != nil {
			continue
		}
		entry, err := backend.open(ctx, permission, true)
		if err != nil {
			if firstError == nil {
				firstError = fmt.Errorf("open workload endpoint %.12s: %w", id, err)
			}
			continue
		}
		active[id] = entry
		controller.Log.Info("Bluetooth audio workload endpoint ready", "node", controller.Node, "grant", id[:12])
	}
	return firstError
}

func (controller *Controller) withdraw(active map[string]*listener, id string) {
	active[id].close()
	_ = os.Remove(filepath.Join(bluetoothaudio.HostDirectory, id, deviceStateFile))
	delete(active, id)
	controller.Log.Info("Bluetooth audio workload endpoint withdrawn", "node", controller.Node, "grant", id[:12])
}

func (controller *Controller) withdrawAll(active map[string]*listener) {
	for id := range active {
		controller.withdraw(active, id)
	}
}

func (controller *Controller) report(ctx context.Context, node *corev1.Node, inventory deviceinventory.BluetoothAudioInventory) error {
	before := node.DeepCopy()
	encoded, err := json.Marshal(inventory)
	if err != nil {
		return err
	}
	annotations := node.GetAnnotations()
	if annotations == nil {
		annotations = make(map[string]string)
	}
	annotations[bluetoothaudio.InventoryKey] = string(encoded)
	node.SetAnnotations(annotations)
	if err := controller.Kube.Patch(ctx, node, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
		return fmt.Errorf("publish Bluetooth audio inventory: %w", err)
	}
	return nil
}

func (controller *Controller) clearReport(ctx context.Context, node *corev1.Node) error {
	if _, exists := node.Annotations[bluetoothaudio.InventoryKey]; !exists {
		return nil
	}
	before := node.DeepCopy()
	delete(node.Annotations, bluetoothaudio.InventoryKey)
	return controller.Kube.Patch(ctx, node, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}

func adapterRefs(raw string) map[string]string {
	var hardware deviceinventory.Inventory
	if json.Unmarshal([]byte(raw), &hardware) != nil || hardware.SchemaVersion != 1 {
		return nil
	}
	refs := make(map[string]string)
	for _, item := range hardware.Bluetooth {
		if item.Online && item.Adapter != "" && item.ResourceName != "" {
			if _, duplicate := refs[item.Adapter]; duplicate {
				refs[item.Adapter] = ""
				continue
			}
			refs[item.Adapter] = item.ResourceName
		}
	}
	return refs
}

func (controller *Controller) grants(ctx context.Context, pods []corev1.Pod) ([]bluetoothaudio.Grant, error) {
	var apps appv1alpha1.ApplicationList
	if err := controller.Kube.List(ctx, &apps); err != nil {
		return nil, fmt.Errorf("list Workloads Bluetooth audio authorizations: %w", err)
	}
	var result []bluetoothaudio.Grant
	for i := range pods {
		pod := &pods[i]
		grants := pod.Annotations[bluetoothaudio.GrantsKey]
		if pod.Spec.NodeName != controller.Node || !pod.DeletionTimestamp.IsZero() ||
			pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded || grants == "" {
			continue
		}
		name, template, err := controller.workloadTemplate(ctx, pod)
		if err != nil {
			return nil, err
		}
		if template == nil || !sameGrantAnnotations(template.Annotations[bluetoothaudio.GrantsKey], grants) {
			continue
		}
		var decoded []bluetoothaudio.Grant
		if json.Unmarshal([]byte(grants), &decoded) != nil {
			continue
		}
		for _, grant := range decoded {
			if currentGrant(grant, name, pod, apps.Items) {
				result = append(result, grant)
			}
		}
	}
	return result, nil
}

func legacyBlueZPod(pod *corev1.Pod) bool {
	return pod.Status.Phase != corev1.PodFailed && pod.Status.Phase != corev1.PodSucceeded &&
		bluetoothaudio.HasUnscopedBlueZProxy(&pod.Spec)
}

func sameGrantAnnotations(template, pod string) bool {
	// Kubernetes copies these platform annotations verbatim to Pod metadata.
	return template != "" && template == pod
}

func (controller *Controller) workloadTemplate(ctx context.Context, pod *corev1.Pod) (string, *corev1.PodTemplateSpec, error) {
	owner := metav1.GetControllerOf(pod)
	if owner == nil || owner.APIVersion != "apps/v1" {
		return "", nil, nil
	}
	key := client.ObjectKey{Namespace: pod.Namespace, Name: owner.Name}
	switch owner.Kind {
	case "StatefulSet":
		var workload appsv1.StatefulSet
		if err := controller.Kube.Get(ctx, key, &workload); err != nil {
			return "", nil, client.IgnoreNotFound(err)
		}
		if workload.UID == owner.UID && workload.DeletionTimestamp.IsZero() {
			return workload.Name, &workload.Spec.Template, nil
		}
	case "ReplicaSet":
		var replicas appsv1.ReplicaSet
		if err := controller.Kube.Get(ctx, key, &replicas); err != nil {
			return "", nil, client.IgnoreNotFound(err)
		}
		deployment := metav1.GetControllerOf(&replicas)
		if replicas.UID != owner.UID || !replicas.DeletionTimestamp.IsZero() ||
			deployment == nil || deployment.Kind != "Deployment" || deployment.APIVersion != "apps/v1" ||
			replicas.Spec.Template.Annotations[bluetoothaudio.GrantsKey] != pod.Annotations[bluetoothaudio.GrantsKey] {
			return "", nil, nil
		}
		var workload appsv1.Deployment
		if err := controller.Kube.Get(ctx, client.ObjectKey{Namespace: pod.Namespace, Name: deployment.Name}, &workload); err != nil {
			return "", nil, client.IgnoreNotFound(err)
		}
		if workload.UID == deployment.UID && workload.DeletionTimestamp.IsZero() {
			return workload.Name, &workload.Spec.Template, nil
		}
	}
	return "", nil, nil
}

func currentGrant(grant bluetoothaudio.Grant, workload string, pod *corev1.Pod, apps []appv1alpha1.Application) bool {
	if grant.Node != pod.Spec.NodeName || grant.Workload != workload {
		return false
	}
	dir, err := grant.SocketDirectory()
	if err != nil || !hasRestrictedMount(pod, grant.Container, dir) {
		return false
	}
	for _, app := range apps {
		if app.Spec.Namespace != pod.Namespace || string(app.UID) != grant.ApplicationUID || !app.DeletionTimestamp.IsZero() {
			continue
		}
		var accesses []bluetoothaudio.Access
		for _, attachment := range app.Spec.Attachments {
			if attachment.Workload == grant.Workload && attachment.Node == grant.Node && bluetoothaudio.IsCapability(attachment.Type) {
				accesses = append(accesses, bluetoothaudio.Access{Type: attachment.Type, Ref: attachment.Ref})
			}
		}
		return len(accesses) == len(grant.Access) && slices.IndexFunc(grant.Access, func(access bluetoothaudio.Access) bool {
			return !slices.Contains(accesses, access)
		}) == -1
	}
	return false
}

func hasRestrictedMount(pod *corev1.Pod, container, directory string) bool {
	// Verify the actual Pod and accept the platform-managed mount only.
	var volume string
	for _, candidate := range pod.Spec.Volumes {
		if candidate.HostPath != nil && candidate.HostPath.Path == directory {
			if volume != "" || candidate.HostPath.Type == nil || *candidate.HostPath.Type != corev1.HostPathDirectory {
				return false
			}
			volume = candidate.Name
		}
	}
	if volume == "" {
		return false
	}
	var found bool
	for _, group := range [][]corev1.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for _, candidate := range group {
			for _, mount := range candidate.VolumeMounts {
				if mount.Name != volume {
					continue
				}
				if found || candidate.Name != container || !mount.ReadOnly ||
					mount.MountPath != bluetoothaudio.MountPath || mount.SubPath != "" || mount.SubPathExpr != "" {
					return false
				}
				found = true
			}
		}
	}
	for _, candidate := range pod.Spec.EphemeralContainers {
		for _, mount := range candidate.VolumeMounts {
			if mount.Name == volume {
				return false
			}
		}
	}
	return found
}
