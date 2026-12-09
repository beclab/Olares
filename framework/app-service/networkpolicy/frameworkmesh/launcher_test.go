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
	if err := CheckFreshTenantCharts(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-chart", filepath.Join(apps, "systemserver")); err != nil {
		t.Fatal(err)
	}
	if err := CheckFreshTenantCharts(root); err == nil {
		t.Fatal("accepted a retired chart entry")
	}
}
