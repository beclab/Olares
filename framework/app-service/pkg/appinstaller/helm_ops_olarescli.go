package appinstaller

import (
	"context"

	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/olarescli"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// EnsureOlaresCLICredential mints (or reuses) the owner's long-lived Olares
// credential for an app that declares permission.loginOlaresCLI, and writes
// it into the app's namespace for the pod webhook to pick up.
//
// It runs before the chart is installed or upgraded so the Secret exists by
// the time the first (or newly rolled) pod is admitted. An upgrade that newly
// sets the permission updates ApplicationManager config, which is what the
// mutating webhook reads; without a Secret the webhook still mounts
// olares-cli-credential and kubelet holds the pod in ContainerCreating.
//
// Failures are fatal: an app that asked for a credential and silently came
// up without one is worse than an install or upgrade that says why it
// stopped. EnsureCredential itself is idempotent, so an upgrade of an app
// that already had the grant is a no-op.
func (h *HelmOps) EnsureOlaresCLICredential() error {
	if !h.app.LoginOlaresCLI {
		return nil
	}

	store, err := h.olaresCLIStore()
	if err != nil {
		return err
	}
	client, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}

	if err = ensureNamespace(h.ctx, client, h.app.Namespace); err != nil {
		return err
	}

	olaresName, err := kubesphere.GetOlaresName(h.ctx, h.app.OwnerName)
	if err != nil {
		return err
	}
	_, err = store.EnsureCredential(h.ctx, h.app.AppName, h.app.OwnerName, olaresName, h.app.Namespace)
	return err
}

// ReleaseOlaresCLICredential runs even if a later manifest disabled the permission.
func (h *HelmOps) ReleaseOlaresCLICredential() error {
	store, err := h.olaresCLIStore()
	if err != nil {
		return err
	}
	return store.Release(h.ctx, h.app.AppName, h.app.OwnerName, h.app.Namespace)
}

func (h *HelmOps) olaresCLIStore() (*olarescli.Store, error) {
	client, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		return nil, err
	}
	serviceConfig, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	return olarescli.NewStore(client, olarescli.NewClient(serviceConfig)), nil
}

// ensureNamespace creates the app namespace when it does not exist yet. On the
// v1 install path helm is what normally creates it, which is too late for
// anything that has to be in place before the first pod is admitted.
func ensureNamespace(ctx context.Context, client kubernetes.Interface, namespace string) error {
	_, err := client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	_, err = client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   namespace,
			Labels: map[string]string{"name": namespace},
		},
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}
