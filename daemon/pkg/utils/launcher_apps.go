package utils

import (
	"context"
	"encoding/json"
	"strconv"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// LauncherApp is an application the machine's own display can open full
// screen, together with what app-service says it is doing.
type LauncherApp struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
	Kind  string `json:"kind"`
	// State is app-service's own name for the state, passed on as it is.
	State string `json:"state"`
	// Progress is the download percentage. It is only there while images are
	// downloading: no later stage can say how far it is.
	Progress *float64 `json:"progress,omitempty"`
}

// The applications the display knows how to open. Everything else runs in a
// browser window and needs no state of its own.
var launcherAppKinds = map[string]struct{ kind, title string }{
	"windows":       {"windows", "Windows"},
	"windowsarm":    {"windows", "Windows"},
	"steamheadless": {"steam", "Steam"},
}

// ListLauncherApps returns the launcher applications that owner has installed or
// is installing. The other users of this Olares can have a Windows of their own.
// Without an owner it returns everybody's.
func ListLauncherApps(ctx context.Context, owner string) ([]LauncherApp, error) {
	clientset, err := GetAppClientSet()
	if err != nil {
		return nil, err
	}
	managers, err := clientset.AppV1alpha1().ApplicationManagers().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	apps := launcherAppsOf(managers.Items, owner)
	for i := range apps {
		if apps[i].State != string(appv1alpha1.Downloading) {
			continue
		}
		for j := range managers.Items {
			am := &managers.Items[j]
			if am.Spec.AppName != apps[i].Name || owner != "" && am.Spec.AppOwner != owner {
				continue
			}
			// The progress in the manager's own status is not refreshed during a
			// download, so it is worked out from the images as app-service does.
			im, err := clientset.AppV1alpha1().ImageManagers().Get(ctx, am.Name, metav1.GetOptions{})
			if err == nil {
				apps[i].Progress = downloadPercent(im, am)
			}
			break
		}
	}
	return apps, nil
}

func launcherAppsOf(managers []appv1alpha1.ApplicationManager, owner string) []LauncherApp {
	apps := []LauncherApp{}
	for i := range managers {
		am := &managers[i]
		if owner != "" && am.Spec.AppOwner != owner {
			continue
		}
		// A clone has a name of its own and keeps the original's in RawAppName.
		original := am.Spec.RawAppName
		if original == "" {
			original = am.Spec.AppName
		}
		known, ok := launcherAppKinds[original]
		if !ok || am.Spec.Type != appv1alpha1.App {
			continue
		}
		// The manager outlives the application it installed.
		switch am.Status.State {
		case appv1alpha1.Uninstalled, appv1alpha1.PendingCanceled, appv1alpha1.DownloadingCanceled,
			appv1alpha1.InstallingCanceled, "":
			continue
		}
		var config struct{ Title, Icon string }
		_ = json.Unmarshal([]byte(am.Spec.Config), &config)
		if config.Title == "" {
			config.Title = known.title
		}
		apps = append(apps, LauncherApp{
			Name:  am.Spec.AppName,
			Title: config.Title,
			Icon:  config.Icon,
			Kind:  known.kind,
			State: string(am.Status.State),
		})
	}
	return apps
}

// downloadPercent works out how much of an application's images this download
// has fetched: everything on the slowest node, as app-service counts it.
// app-service's own function is not used because its package brings the whole
// containerd client with it. An image whose size nobody has reported yet makes
// the total unknown, and then there is no percentage rather than a guess.
func downloadPercent(im *appv1alpha1.ImageManager, am *appv1alpha1.ApplicationManager) *float64 {
	var listed []struct {
		Name string
		Size int64
	}
	_ = json.Unmarshal([]byte(am.Annotations["applications.app.bytetrade.io/images"]), &listed)
	sizes := map[string]int64{}
	for _, image := range listed {
		sizes[image.Name] = image.Size
	}

	var slowest *float64
	for _, node := range im.Spec.Nodes {
		var offset, total int64
		for _, ref := range im.Spec.Refs {
			condition := im.Status.Conditions[node][ref.Name]
			size, _ := strconv.ParseInt(condition["total"], 10, 64)
			if size <= 0 {
				size = sizes[ref.Name]
			}
			if size <= 0 {
				return nil
			}
			done, _ := strconv.ParseInt(condition["offset"], 10, 64)
			offset += min(done, size)
			total += size
		}
		if total == 0 {
			return nil
		}
		if percent := float64(offset) / float64(total) * 100; slowest == nil || percent < *slowest {
			slowest = &percent
		}
	}
	return slowest
}
