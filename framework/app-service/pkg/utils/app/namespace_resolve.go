package app

import (
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
)

// ResolveInstallNamespace returns the Kubernetes namespace used for a new
// install. It never honors ApplicationConfig.Namespace as a manifest-provided
// override (that field is only meaningful after persistence on an
// ApplicationManager). Order: middleware → shared → <app>-<owner>.
func ResolveInstallNamespace(app, owner string, cfg *appcfg.ApplicationConfig) string {
	if cfg != nil && cfg.IsMiddleware() {
		name := cfg.AppName
		if name == "" {
			name = app
		}
		return fmt.Sprintf("%s-%s", name, "middleware")
	}
	if cfg != nil && cfg.IsShared() {
		return SharedAppNamespace(app)
	}
	return fmt.Sprintf("%s-%s", app, owner)
}

// RetryNamespaceDelete tolerates concurrent label updates during rollback.
// Recheck ownership against each fresh revision, never a replacement namespace.
func RetryNamespaceDelete(read func() (*core.Namespace, error), remove func(*core.Namespace) error) error {
	var uid types.UID
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		ns, err := read()
		if err != nil {
			return err
		}
		if ns.UID == "" || (uid != "" && uid != ns.UID) {
			return fmt.Errorf("namespace %q identity changed during deletion", ns.Name)
		}
		uid = ns.UID
		return remove(ns)
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
