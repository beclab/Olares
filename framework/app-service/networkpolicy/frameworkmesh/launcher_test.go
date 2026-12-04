package frameworkmesh

import (
	"errors"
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
