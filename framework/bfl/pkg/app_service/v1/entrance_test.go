package app_service

import (
	"encoding/json"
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

func TestAppListReturnsConfiguredThirdLevelDomainOnEntrance(t *testing.T) {
	app := appv1.Application{Spec: appv1.ApplicationSpec{
		Appid: "abc12345",
		Name:  "myapp",
		Entrances: []appv1.Entrance{
			{Name: "web"},
			{Name: "admin"},
		},
		Settings: map[string]string{
			"customDomain": `{"web":{"third_level_domain":"myweb","third_party_domain":""},"admin":{"third_level_domain":"","third_party_domain":""}}`,
		},
	}}

	apps, err := (&Client{}).getAppListFromData([]appv1.Application{app})
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || len(apps[0].Entrances) != 2 {
		t.Fatalf("unexpected app list: %+v", apps)
	}
	if got := apps[0].Entrances[0].ThirdLevelDomain; got != "myweb" {
		t.Fatalf("web third_level_domain = %q, want %q", got, "myweb")
	}
	if got := apps[0].Entrances[1].ThirdLevelDomain; got != "" {
		t.Fatalf("admin third_level_domain = %q, want empty", got)
	}

	raw, err := json.Marshal(apps[0].Entrances[0])
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["thirdLevelDomain"] != "myweb" {
		t.Fatalf("json thirdLevelDomain = %#v, want %q", payload["thirdLevelDomain"], "myweb")
	}
	if _, ok := payload["third_level_domain"]; ok {
		t.Fatalf("json still has third_level_domain: %#v", payload["third_level_domain"])
	}
}

func TestAppListReturnsEmptyThirdLevelDomainWhenUnset(t *testing.T) {
	app := appv1.Application{Spec: appv1.ApplicationSpec{
		Appid: "abc12345",
		Name:  "myapp",
		Entrances: []appv1.Entrance{
			{Name: "web"},
		},
	}}

	apps, err := (&Client{}).getAppListFromData([]appv1.Application{app})
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || len(apps[0].Entrances) != 1 {
		t.Fatalf("unexpected app list: %+v", apps)
	}
	if got := apps[0].Entrances[0].ThirdLevelDomain; got != "" {
		t.Fatalf("unset third_level_domain = %q, want empty", got)
	}
}

func TestAppListIgnoresMalformedCustomDomain(t *testing.T) {
	app := appv1.Application{Spec: appv1.ApplicationSpec{
		Appid: "abc12345",
		Name:  "myapp",
		Entrances: []appv1.Entrance{
			{Name: "web"},
		},
		Settings: map[string]string{
			"customDomain": `{not-json`,
		},
	}}

	apps, err := (&Client{}).getAppListFromData([]appv1.Application{app})
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || len(apps[0].Entrances) != 1 {
		t.Fatalf("unexpected app list: %+v", apps)
	}
	if got := apps[0].Entrances[0].ThirdLevelDomain; got != "" {
		t.Fatalf("malformed customDomain third_level_domain = %q, want empty", got)
	}
}
