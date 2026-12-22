package apiserver

import (
	"context"
	"net/http"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/emicklei/go-restful/v3"
	"golang.org/x/sync/errgroup"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type attachmentWorkload struct {
	Metadata metav1.ObjectMeta `json:"metadata"`
	Spec     struct {
		Replicas *int32                `json:"replicas"`
		Selector *metav1.LabelSelector `json:"selector"`
		Template struct {
			Spec corev1.PodSpec `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

type attachmentWorkloads struct {
	Namespace    string               `json:"namespace"`
	Deployments  []attachmentWorkload `json:"deployments"`
	StatefulSets []attachmentWorkload `json:"statefulsets"`
	Pods         []corev1.Pod         `json:"pods"`
}

// These endpoints are only for the authenticated desktop adapter. A
// browser-supplied user header alone must not unlock cluster inventory.
func (h *Handler) inventoryCaller(req *restful.Request, resp *restful.Response) bool {
	owner, _ := req.Request.Context().Value(desktopIdentity{}).(string)
	if owner == "" || owner != getCurrentUser(req) {
		http.Error(resp, "Forbidden", http.StatusForbidden)
		return false
	}
	_, ok := h.activeCaller(req, resp)
	return ok
}

func (h *Handler) applicationWorkloads(req *restful.Request, resp *restful.Response) {
	if !h.inventoryCaller(req, resp) {
		return
	}
	app, err := getAppByName(req, resp)
	if err != nil {
		return
	}
	ctx := req.Request.Context()
	var namespace corev1.Namespace
	if err := h.ctrlClient.Get(ctx, client.ObjectKey{Name: app.Spec.Namespace}, &namespace); err != nil {
		api.HandleError(resp, req, err)
		return
	}
	allowed, selector := workloadScope(app, &namespace, getCurrentUser(req))
	if !allowed {
		resp.WriteErrorString(http.StatusNotFound, "Application workload namespace not found")
		return
	}
	result, err := readAttachmentWorkloads(ctx, h.ctrlClient, namespace.Name, selector)
	if err != nil {
		api.HandleError(resp, req, err)
		return
	}
	resp.WriteAsJson(result)
}

func workloadScope(app *appapi.Application, ns *corev1.Namespace, tenant string) (bool, client.MatchingLabels) {
	if tenant == "" || tenant != app.Spec.Owner || app.DeletionTimestamp != nil || ns.Name == "" || ns.Name != app.Spec.Namespace || ns.DeletionTimestamp != nil || ns.Labels[security.NamespaceOwnerLabel] != tenant {
		return false, nil
	}
	if app.Spec.IsSysApp {
		// Several system applications share this namespace. The desktop's
		// chart label selects only the requested workload and its Pods.
		return app.Spec.Name == "olares-app" && ns.Name == "user-space-"+tenant && ns.Labels[security.NamespaceTypeLabel] == security.UserSpace,
			client.MatchingLabels{"app": "olares-app"}
	}
	namespaceType := ns.Labels[security.NamespaceTypeLabel]
	if (namespaceType != "" && namespaceType != security.Internal) || security.IsUnderLayerNamespace(ns.Name) || security.IsOSGpuNamespace(ns.Name) || security.IsUserSpaceNamespaces(ns.Name) || security.IsUserSystemNamespaces(ns.Name) {
		return false, nil
	}
	return ns.Labels[security.NamespaceSharedLabel] != "true" && ns.Name == app.Spec.Name+"-"+tenant, nil
}

func readAttachmentWorkloads(ctx context.Context, reader client.Reader, namespace string, selector client.MatchingLabels) (attachmentWorkloads, error) {
	var deployments appsv1.DeploymentList
	var statefulSets appsv1.StatefulSetList
	var pods corev1.PodList
	group, ctx := errgroup.WithContext(ctx)
	for _, list := range []client.ObjectList{&deployments, &statefulSets, &pods} {
		group.Go(func() error { return reader.List(ctx, list, client.InNamespace(namespace), selector) })
	}
	if err := group.Wait(); err != nil {
		return attachmentWorkloads{}, err
	}
	result := attachmentWorkloads{
		Namespace: namespace, Deployments: make([]attachmentWorkload, 0, len(deployments.Items)),
		StatefulSets: make([]attachmentWorkload, 0, len(statefulSets.Items)), Pods: make([]corev1.Pod, 0, len(pods.Items)),
	}
	for _, item := range deployments.Items {
		result.Deployments = append(result.Deployments, projectAttachmentWorkload(item.Name, item.Spec.Replicas, item.Spec.Selector, item.Spec.Template.Spec))
	}
	for _, item := range statefulSets.Items {
		result.StatefulSets = append(result.StatefulSets, projectAttachmentWorkload(item.Name, item.Spec.Replicas, item.Spec.Selector, item.Spec.Template.Spec))
	}
	for _, item := range pods.Items {
		pod := corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: item.Name, CreationTimestamp: item.CreationTimestamp, Labels: item.Labels},
			Spec:       corev1.PodSpec{NodeName: item.Spec.NodeName, Containers: attachmentContainers(item.Spec.Containers)},
			Status:     corev1.PodStatus{Phase: item.Status.Phase},
		}
		for _, condition := range item.Status.Conditions {
			if condition.Type == corev1.PodReady {
				pod.Status.Conditions = []corev1.PodCondition{{Type: condition.Type, Status: condition.Status}}
				break
			}
		}
		result.Pods = append(result.Pods, pod)
	}
	return result, nil
}

func projectAttachmentWorkload(name string, replicas *int32, selector *metav1.LabelSelector, spec corev1.PodSpec) attachmentWorkload {
	workload := attachmentWorkload{Metadata: metav1.ObjectMeta{Name: name}}
	workload.Spec.Replicas, workload.Spec.Selector = replicas, selector
	workload.Spec.Template.Spec = corev1.PodSpec{
		Containers: attachmentContainers(spec.Containers), NodeName: spec.NodeName,
		NodeSelector: spec.NodeSelector, Tolerations: spec.Tolerations,
	}
	if spec.Affinity != nil && spec.Affinity.NodeAffinity != nil {
		workload.Spec.Template.Spec.Affinity = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution,
		}}
	}
	return workload
}

func attachmentContainers(containers []corev1.Container) []corev1.Container {
	result := make([]corev1.Container, 0, len(containers))
	for _, container := range containers {
		result = append(result, corev1.Container{Name: container.Name})
	}
	return result
}

func (h *Handler) attachmentInventoryNodes(req *restful.Request, resp *restful.Response) {
	if !h.inventoryCaller(req, resp) {
		return
	}
	var nodes corev1.NodeList
	if err := h.ctrlClient.List(req.Request.Context(), &nodes); err != nil {
		api.HandleError(resp, req, err)
		return
	}
	result := make([]corev1.Node, 0, len(nodes.Items))
	for _, node := range nodes.Items {
		capacity := corev1.ResourceList{}
		for _, key := range []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory} {
			if quantity, ok := node.Status.Capacity[key]; ok {
				capacity[key] = quantity
			}
		}
		result = append(result, corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: node.Name, Labels: node.Labels, Annotations: map[string]string{"bytetrade.io/devices": node.Annotations["bytetrade.io/devices"]}},
			Spec:       corev1.NodeSpec{Taints: node.Spec.Taints, Unschedulable: node.Spec.Unschedulable},
			Status:     corev1.NodeStatus{Capacity: capacity},
		})
	}
	resp.WriteAsJson(map[string]any{"result": result})
}
