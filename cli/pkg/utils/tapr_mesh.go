package utils

import (
	"context"
	"fmt"
	"slices"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func WaitForTAPRMesh(ctx context.Context, config *rest.Config) error {
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	if err := wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		return taprWorkloadsReady(ctx, client)
	}); err != nil {
		return fmt.Errorf("wait for TAPR mesh rollout: %w", err)
	}
	return observation.Wait(ctx, client, "tapr", "")
}

func tenantProxyRetired(ctx context.Context, kube kubernetes.Interface) (bool, error) {
	controller, err := kube.AppsV1().Deployments("kube-system").Get(ctx, catalog.Owner, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return controller.Spec.Template.Annotations[catalog.TenantProxyAnnotation] == "retired", nil
}

const taprAccount = "middleware-operator"

func taprWorkloadsReady(ctx context.Context, client kubernetes.Interface) (bool, error) {
	deploy, err := client.AppsV1().Deployments("os-platform").Get(ctx, "tapr-middleware", metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	const cohort = "traffic.olares.io/tapr-http-mesh"
	if deploy.Spec.Template.Labels[cohort] != "required" || deploy.Spec.Template.Spec.ServiceAccountName != taprAccount {
		return false, fmt.Errorf("TAPR deployment is not enrolled in the required mesh")
	}
	if deploy.Spec.Replicas == nil || *deploy.Spec.Replicas < 1 || deploy.Generation != deploy.Status.ObservedGeneration ||
		deploy.Status.Replicas != *deploy.Spec.Replicas || deploy.Status.UpdatedReplicas != *deploy.Spec.Replicas ||
		deploy.Status.ReadyReplicas != *deploy.Spec.Replicas {
		return false, nil
	}
	pods, err := client.CoreV1().Pods("os-platform").List(ctx, metav1.ListOptions{LabelSelector: "app=tapr-middleware"})
	if err != nil {
		return false, err
	}
	if len(pods.Items) != int(*deploy.Spec.Replicas) {
		return false, nil
	}
	for _, pod := range pods.Items {
		if !readyTAPRProxy(pod) {
			return false, nil
		}
	}
	return true, nil
}

func readyTAPRProxy(pod corev1.Pod) bool {
	return pod.Spec.ServiceAccountName == taprAccount && pod.Labels["traffic.olares.io/tapr-http-mesh"] == "required" &&
		pod.Annotations["config.linkerd.io/default-inbound-policy"] == "deny" && readyNativeLinkerdProxy(pod)
}

func readyNativeLinkerdProxy(pod corev1.Pod) bool {
	return pod.DeletionTimestamp == nil && !pod.Spec.HostNetwork &&
		pod.Labels["linkerd.io/control-plane-ns"] == "os-mesh" &&
		slices.ContainsFunc(pod.Spec.InitContainers, func(container corev1.Container) bool {
			return container.Name == "linkerd-init"
		}) &&
		slices.ContainsFunc(pod.Spec.InitContainers, func(container corev1.Container) bool {
			return container.Name == "linkerd-proxy" && container.RestartPolicy != nil &&
				*container.RestartPolicy == corev1.ContainerRestartPolicyAlways
		}) &&
		slices.ContainsFunc(pod.Status.InitContainerStatuses, func(status corev1.ContainerStatus) bool {
			return status.Name == "linkerd-proxy" && status.Ready
		})
}
