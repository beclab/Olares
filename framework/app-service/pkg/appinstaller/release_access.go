package appinstaller

import (
	"os"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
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
		ns.ObjectMeta = meta.ObjectMeta{Name: name, Labels: map[string]string{"name": name, constants.ApplicationNameLabel: h.app.AppName, constants.ApplicationInstallUserLabel: h.app.OwnerName}}
		err = c.Create(h.ctx, &ns)
	}
	if err != nil {
		return err
	}
	return mesh.BindRelease(h.ctx, c, &ns, h.app.AppName, h.app.OwnerName)
}
