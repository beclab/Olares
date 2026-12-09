package utils

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const vaultMeshReadyAnnotation = "traffic.olares.io/mesh-ready"

// WaitForVaultMesh waits for Vault's post-injector rollout on bundles that stage it.
func WaitForVaultMesh(ctx context.Context, config *rest.Config, frameworkChart string) error {
	template, err := os.ReadFile(filepath.Join(frameworkChart, "templates", "deploy", "vault_server_deploy.yaml"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read Vault mesh template: %w", err)
	}
	if !bytes.Contains(template, []byte(vaultMeshReadyAnnotation+`: "true"`)) {
		return nil
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	if err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		return vaultMeshRolloutReady(ctx, client)
	}); err != nil {
		return fmt.Errorf("wait for Vault native Linkerd rollout: %w", err)
	}
	return nil
}

func vaultMeshRolloutReady(ctx context.Context, client kubernetes.Interface) (bool, error) {
	deploy, err := client.AppsV1().Deployments(frameworkRelease).Get(ctx, "vault-server", metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	if deploy.Spec.Template.Annotations[vaultMeshReadyAnnotation] != "true" || deploy.DeletionTimestamp != nil ||
		deploy.Spec.Replicas == nil || *deploy.Spec.Replicas < 1 || deploy.Status.Replicas != *deploy.Spec.Replicas ||
		systemcomponents.AssertDeploymentReady(deploy) != nil {
		return false, nil
	}
	pods, err := client.CoreV1().Pods(frameworkRelease).List(ctx, metav1.ListOptions{LabelSelector: "app=vault-server"})
	if err != nil {
		return false, err
	}
	if len(pods.Items) != int(*deploy.Spec.Replicas) {
		return false, nil
	}
	for _, pod := range pods.Items {
		if pod.Annotations[vaultMeshReadyAnnotation] != "true" || !readyNativeLinkerdProxy(pod) ||
			pod.Annotations["config.linkerd.io/skip-inbound-ports"] != "" ||
			pod.Annotations["config.linkerd.io/skip-outbound-ports"] != "" ||
			pod.Annotations["config.linkerd.io/skip-subnets"] != "" {
			return false, nil
		}
	}
	return true, nil
}
