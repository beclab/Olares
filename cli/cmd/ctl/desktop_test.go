package ctl

import "testing"

func TestDesktopRegistration(t *testing.T) {
	for _, remote := range []string{"", "1"} {
		t.Setenv("OLARES_CLI_REMOTE_ONLY", remote)
		root := NewDefaultCommand()
		cmd, _, err := root.Find([]string{"desktop", "start"})
		if remote == "1" {
			if err == nil {
				t.Error("desktop should be unavailable in remote mode")
			}
		} else if err != nil || cmd.CommandPath() != "olares-cli desktop start" {
			t.Errorf("desktop start not registered: %v", err)
		}
	}
}
