package frameworkmesh

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLauncherPolicyGate(t *testing.T) {
	for _, tc := range []struct{ previous, fail, want string }{
		{"", "", "enroll wait launch"},
		{LauncherEnrollmentChart, "", "enroll wait launch"},
		{"launcher", "", "wait launch"},
		{"foreign", "", ""},
		{"", "enroll", "enroll"},
		{"", "wait", "enroll wait"},
		{LauncherEnrollmentChart, "wait", "enroll wait"},
		{"launcher", "wait", "wait"},
		{"", "launch", "enroll wait launch"},
	} {
		var calls []string
		failure := errors.New("unavailable")
		step := func(name string) func() error {
			return func() error {
				calls = append(calls, name)
				if name == tc.fail {
					return failure
				}
				return nil
			}
		}
		err := InstallLauncher(tc.previous, step("enroll"), step("wait"), step("launch"))
		if strings.Join(calls, " ") != tc.want || (tc.fail != "" && !errors.Is(err, failure)) || (tc.fail == "" && (err != nil) != (tc.previous == "foreign")) {
			t.Errorf("%+v: calls %v, error %v", tc, calls, err)
		}
	}
}

func TestFreshTenantChartGeneration(t *testing.T) {
	root := t.TempDir()
	apps := filepath.Join(root, "apps")
	if err := os.Mkdir(apps, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"wizard", "auth", "systemserver", ".backup"} {
		if err := os.Mkdir(filepath.Join(apps, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	names, err := FreshTenantApps(apps)
	if err != nil || strings.Join(names, ",") != "auth,wizard" {
		t.Fatalf("selected %v: %v", names, err)
	}
	if err := os.Remove(filepath.Join(apps, "systemserver")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-chart", filepath.Join(apps, "systemserver")); err != nil {
		t.Fatal(err)
	}
	if _, err := FreshTenantApps(apps); err == nil {
		t.Fatal("accepted a retired chart entry")
	}
}

func TestDirectTenantAuth(t *testing.T) {
	const direct = "  externalName: authelia-backend.os-framework.svc.cluster.local"
	const legacy = "  externalName: authelia-backend.user-system-{{ .Values.bfl.username }}.svc.cluster.local"
	root := t.TempDir()
	dir := filepath.Join(root, "apps", "auth", "templates")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source       string
		direct, fail bool
	}{
		{direct, true, false}, {legacy, false, false},
		{"#" + direct, false, true}, {direct + "\n" + legacy, false, true},
	} {
		if err := os.WriteFile(filepath.Join(dir, "auth_deploy.yaml"), []byte(tc.source), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := DirectTenantAuth(root)
		if got != tc.direct || (err != nil) != tc.fail {
			t.Errorf("%q: direct=%v error=%v", tc.source, got, err)
		}
	}
}
