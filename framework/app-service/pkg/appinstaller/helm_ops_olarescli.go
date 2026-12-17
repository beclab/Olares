package appinstaller

import (
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/olarescli"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"

	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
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
	if _, err = h.appNamespace(h.app.Namespace, false); err != nil {
		return err
	}

	olaresName, err := kubesphere.GetOlaresName(h.ctx, h.app.OwnerName)
	if err != nil {
		return err
	}
	_, err = store.EnsureCredential(h.ctx, h.app.AppName, h.app.OwnerName, olaresName, h.app.Namespace)
	return err
}

// ReleaseOlaresCLICredential revokes the app's grant and removes the Secret.
//
// Uninstall must not fail on this: the release is already gone by the time it
// runs, and refusing to finish teardown because lldap was briefly unreachable
// would leave the app stuck. A grant that outlives its app is a real (if
// bounded) exposure, so the failure is logged loudly rather than swallowed.
func (h *HelmOps) ReleaseOlaresCLICredential() {
	if !h.app.LoginOlaresCLI {
		return
	}
	store, err := h.olaresCLIStore()
	if err != nil {
		klog.Errorf("Failed to build olares-cli client while uninstalling %s: %v", h.app.AppName, err)
		return
	}
	if err = store.Release(h.ctx, h.app.AppName, h.app.OwnerName, h.app.Namespace); err != nil {
		klog.Errorf("Failed to revoke olares-cli credential of app %s (user %s); "+
			"the grant may outlive the app and has to be revoked by hand: %v",
			h.app.AppName, h.app.OwnerName, err)
	}
}

func (h *HelmOps) olaresCLIStore() (*olarescli.Store, error) {
	client, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		return nil, err
	}
	// app-service's own ServiceAccount token, not h.token: lldap authorizes
	// the derive endpoints by TokenReview against a list of platform service
	// accounts, and h.token belongs to the user's namespace.
	saToken, err := utils.GetServerServiceAccountToken()
	if err != nil {
		return nil, err
	}
	return olarescli.NewStore(client, olarescli.NewClient(saToken)), nil
}
