package app_service

import (
	"testing"

	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
)

func TestAppListPreservesDevEntranceTypeAndPort(t *testing.T) {
	app := appv1.Application{Spec: appv1.ApplicationSpec{
		Appid: "ff9b1299",
		Entrances: []appv1.Entrance{
			{Name: "terminal", Port: 80},
			{Name: "dev-1455", Type: appv1.EntranceTypeDev, Port: 1455, Invisible: true},
		},
	}}
	apps, err := (&Client{}).getAppListFromData([]appv1.Application{app})
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || len(apps[0].Entrances) != 2 {
		t.Fatalf("unexpected app list: %+v", apps)
	}
	got := apps[0].Entrances[1]
	if got.Type != appv1.EntranceTypeDev || got.Port != 1455 || !got.Invisible {
		t.Fatalf("dev entrance routing fields were lost: %+v", got)
	}
}
