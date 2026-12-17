package systemenv

import (
	"os"
	"testing"
)

func TestProcessEnvPreservesTrafficPins(t *testing.T) {
	for _, name := range []string{"TRAFFIC_INSTALLATION_UID", "TRAFFIC_GUARD_UID", "TRAFFIC_DESKTOP_UID"} {
		t.Setenv(name, "installed")
		if err := SetEnvAndAlias(name, "changed"); err != nil || os.Getenv(name) != "installed" {
			t.Fatalf("changed installation pin %s: %v", name, err)
		}
	}
}
