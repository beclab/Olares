package attachments

import (
	"context"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	userspacev1 "github.com/beclab/Olares/framework/app-service/pkg/users/userspace/v1"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/types"
	"os"
	"path/filepath"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"strings"
)

func ResolvePath(ctx context.Context, c client.Client, cfg *appcfg.ApplicationConfig, attachment appv1alpha1.Attachment) (string, error) {
	parts := strings.Split(attachment.Ref, "/")
	if len(parts) < 3 {
		return "", fmt.Errorf("invalid folder ref %q", attachment.Ref)
	}
	if parts[0] == "external" {
		if len(parts) < 4 || attachment.Node == "" || attachment.Node != parts[1] {
			return "", fmt.Errorf("external folder node must match ref %q", attachment.Ref)
		}
		sharedRoot := os.Getenv("SHARED_LIB_PATH")
		if sharedRoot == "" {
			return "", fmt.Errorf("external folder root is unavailable")
		}
		return filepath.Join(append([]string{sharedRoot}, parts[2:]...)...), nil
	}
	rootPath := userspacev1.DefaultRootPath
	if configured := os.Getenv(userspacev1.OlaresRootPath); configured != "" {
		rootPath = configured
	}
	if parts[0] == "drive" && parts[1] == "Common" {
		root := filepath.Join(rootPath, "rootfs", "Common")
		return filepath.Join(append([]string{root}, parts[2:]...)...), nil
	}
	var bfl appsv1.StatefulSet
	if err := c.Get(ctx, types.NamespacedName{Name: "bfl", Namespace: "user-space-" + cfg.OwnerName}, &bfl); err != nil {
		return "", err
	}
	userspaceRoot := bfl.Annotations[constants.UserSpaceDirKey]
	if userspaceRoot == "" {
		return "", fmt.Errorf("userspace path is unavailable for %s", cfg.OwnerName)
	}
	switch {
	case parts[1] == "Home":
		root := filepath.Join(userspaceRoot, "Home")
		return filepath.Join(append([]string{root}, parts[2:]...)...), nil
	case parts[1] == "Data" && len(parts) >= 4 && parts[2] == cfg.AppName:
		root := filepath.Join(userspaceRoot, "Data", cfg.AppName)
		return filepath.Join(append([]string{root}, parts[3:]...)...), nil
	default:
		return "", fmt.Errorf("folder ref %q is outside an allowed root", attachment.Ref)
	}
}
