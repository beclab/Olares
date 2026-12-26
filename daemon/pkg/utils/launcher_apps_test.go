package utils

import (
	"testing"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
)

func TestLauncherAppsOf(t *testing.T) {
	manager := func(name string, state appv1alpha1.ApplicationManagerState) appv1alpha1.ApplicationManager {
		var am appv1alpha1.ApplicationManager
		am.Spec.AppName = name
		am.Spec.Type = appv1alpha1.App
		am.Spec.AppOwner = "alice"
		am.Status.State = state
		return am
	}
	got := launcherAppsOf([]appv1alpha1.ApplicationManager{
		manager("jellyfin", appv1alpha1.Running),
		manager("windows", appv1alpha1.Uninstalled),
		manager("windowsarm", appv1alpha1.Running),
		manager("steamheadless", appv1alpha1.Downloading),
	}, "alice")
	if len(got) != 2 {
		t.Fatalf("got %d apps, want Windows and Steam: %+v", len(got), got)
	}
	if got[0].Kind != "windows" || got[0].State != "running" || got[0].Title != "Windows" {
		t.Errorf("windows = %+v", got[0])
	}
	if got[1].Kind != "steam" || got[1].State != "downloading" || got[1].Progress != nil {
		t.Errorf("steam = %+v", got[1])
	}
	if apps := launcherAppsOf(nil, ""); apps == nil {
		t.Error("no apps must be an empty list on the wire, not null")
	}
}

func TestLauncherAppsOfOneUser(t *testing.T) {
	var am appv1alpha1.ApplicationManager
	am.Spec.AppName, am.Spec.AppOwner, am.Spec.Type = "windows", "bob", appv1alpha1.App
	am.Status.State = appv1alpha1.Running
	managers := []appv1alpha1.ApplicationManager{am}
	for owner, want := range map[string]int{"alice": 0, "bob": 1, "": 1} {
		if got := launcherAppsOf(managers, owner); len(got) != want {
			t.Errorf("%q sees %d", owner, len(got))
		}
	}
}

func TestDownloadPercentIsTheSlowestNode(t *testing.T) {
	im := &appv1alpha1.ImageManager{}
	im.Spec.Nodes = []string{"a", "b"}
	im.Spec.Refs = []appv1alpha1.Ref{{Name: "one"}, {Name: "two"}}
	im.Status.Conditions = map[string]map[string]map[string]string{
		"a": {"one": {"offset": "100", "total": "100"}, "two": {"offset": "100", "total": "100"}},
		"b": {"one": {"offset": "50", "total": "100"}, "two": {"offset": "0", "total": "100"}},
	}
	am := &appv1alpha1.ApplicationManager{}
	if got := downloadPercent(im, am); got == nil || *got != 25 {
		t.Fatalf("got %v, want 25", got)
	}

	delete(im.Status.Conditions["b"], "two")
	if got := downloadPercent(im, am); got != nil {
		t.Fatalf("got %v for an image of unknown size, want no percentage", *got)
	}
	am.Annotations = map[string]string{"applications.app.bytetrade.io/images": `[{"Name":"two","Size":400}]`}
	if got := downloadPercent(im, am); got == nil || *got != 10 {
		t.Fatalf("got %v, want 10 with the size from the image list", got)
	}
}
