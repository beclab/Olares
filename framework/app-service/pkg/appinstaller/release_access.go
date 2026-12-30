package appinstaller

import (
	"os"

	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// PrepareReleaseAccess must precede the first Helm history query.
func (h *HelmOps) PrepareReleaseAccess(name string) error {
	if os.Getenv("TRAFFIC_ENTRY_UID") == "" || !mesh.ReleaseNamespace(name) {
		return nil
	}
	c, err := client.New(h.kubeConfig, client.Options{})
	if err != nil {
		return err
	}
	var ns core.Namespace
	err = c.Get(h.ctx, client.ObjectKey{Name: name}, &ns)
	if apierrors.IsNotFound(err) {
		ns = *mesh.NewReleaseNamespace(name, h.app.AppName, h.app.OwnerName, "")
		err = c.Create(h.ctx, &ns)
		if apierrors.IsAlreadyExists(err) {
			// AppEnv or an overlapping retry won creation. Only trust persisted labels.
			ns = core.Namespace{}
			err = c.Get(h.ctx, client.ObjectKey{Name: name}, &ns)
		}
	}
	if err != nil {
		return err
	}
	return mesh.BindRelease(h.ctx, c, &ns, h.app.AppName, h.app.OwnerName)
}
