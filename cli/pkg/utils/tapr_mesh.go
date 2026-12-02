package utils

import (
	"context"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func WaitForTAPRMesh(ctx context.Context, config *rest.Config) error {
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	policy, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	if err := wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		return taprMeshRolloutReady(ctx, client)
	}); err != nil {
		return fmt.Errorf("wait for TAPR mesh rollout: %w", err)
	}
	return waitForLauncherRoutes(ctx, policy, []launcherRoute{
		{namespace: "os-platform", name: "tapr-request-info", server: "tapr-http", authorization: "tapr-request-info"},
		{namespace: "os-platform", name: "tapr-control-hub", server: "tapr-http", authorization: "tapr-control-hub"},
	})
}

func taprMeshRolloutReady(ctx context.Context, client kubernetes.Interface) (bool, error) {
	deploy, err := client.AppsV1().Deployments("os-platform").Get(ctx, "tapr-middleware", metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	const cohort = "traffic.olares.io/tapr-http-mesh"
	if deploy.Spec.Template.Labels[cohort] != "required" {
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
	egress, err := client.NetworkingV1().NetworkPolicies("os-framework").Get(ctx, "olares-platform-tapr-http-egress", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// On a clean install the controller can still be waiting for evidence
		// before enabling namespace egress isolation.
		_, err = client.NetworkingV1().NetworkPolicies("os-framework").Get(ctx, "olares-traffic-group-default-deny", metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	}
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(egress.Spec.Egress, func(rule netv1.NetworkPolicyEgressRule) bool {
		return len(rule.Ports) == 1 && rule.Ports[0].Port != nil && *rule.Ports[0].Port == intstr.FromInt32(4143)
	}), nil
}

func readyTAPRProxy(pod corev1.Pod) bool {
	return pod.Labels["traffic.olares.io/tapr-http-mesh"] == "required" &&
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
