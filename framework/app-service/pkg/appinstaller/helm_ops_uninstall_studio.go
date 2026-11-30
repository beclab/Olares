package appinstaller

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const (
	studioAssetsMount             = "/studio-assets"
	studioAssetsCleanupAnnotation = "applications.app.bytetrade.io/clean-studio-assets"
)

// prepareStudioAssetsCleanup recognises the storage mount used by installed
// Studio charts. The namespace annotation survives Helm release removal so a
// retry can finish the deletion even if the Deployment is already gone.
func prepareStudioAssetsCleanup(ctx context.Context, client kubernetes.Interface, app *appcfg.ApplicationConfig, deleteData bool) (bool, error) {
	if !deleteData || !app.IsShared() || len(validation.IsDNS1123Label(app.AppName)) > 0 ||
		app.Namespace != apputils.SharedAppNamespace(app.AppName) {
		return false, nil
	}

	namespaces := client.CoreV1().Namespaces()
	namespace, err := namespaces.Get(ctx, app.Namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if namespace.Annotations[studioAssetsCleanupAnnotation] == "true" {
		return true, nil
	}

	deployment, err := client.AppsV1().Deployments(app.Namespace).Get(ctx, app.AppName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	wantPath := filepath.Join(appCommonHostPath(), "Studio", app.AppName)
	for _, volume := range deployment.Spec.Template.Spec.Volumes {
		if volume.Name == "studio-files" && volume.HostPath != nil && volume.HostPath.Path == wantPath {
			_, err := namespaces.Patch(ctx, app.Namespace, types.MergePatchType,
				[]byte(`{"metadata":{"annotations":{"`+studioAssetsCleanupAnnotation+`":"true"}}}`), metav1.PatchOptions{})
			return err == nil, err
		}
	}
	return false, nil
}

func removeStudioAssets(studioRoot, appName string) error {
	root, err := os.OpenRoot(studioRoot)
	if err != nil {
		return err
	}
	defer root.Close()

	entry, err := root.Lstat(appName)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !entry.IsDir() {
		return errors.New("Studio asset path is not a directory")
	}

	appRoot, err := root.OpenRoot(appName)
	if err != nil {
		return err
	}
	defer appRoot.Close()
	opened, err := appRoot.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(entry, opened) {
		return errors.New("Studio asset directory changed during cleanup")
	}
	// All Studio uploads and outputs for this app live under .users.
	// Root.RemoveAll removes symlinks without following them.
	return appRoot.RemoveAll(".users")
}
