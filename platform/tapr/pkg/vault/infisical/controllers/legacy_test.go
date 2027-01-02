package controllers

import "testing"

func TestVisibleSecretsLegacyOnly(t *testing.T) {
	list := []plainSecret{{unreadable: true}, {name: "settings-backup-other", unreadable: true}}
	for _, name := range []string{
		"integration-account:google", "integration-account:awss3:AK", "cookie:.example.com",
		"cookie:.example.com:alice", "drive-pkce:1", "settings-backup-plan", "integration-account:", "other",
	} {
		list = append(list, plainSecret{name: name})
	}
	if got := len(visibleSecrets(list, "prod", true)); got != 6 {
		t.Fatalf("got %d records, want 6", got)
	}
	if got := len(visibleSecrets(list, "prod", false)); got != len(list) {
		t.Fatalf("got %d records, want all", got)
	}
}

func TestReservedWorkspace(t *testing.T) {
	for name, want := range map[string]bool{"integration": true, "integration-a": true, "settings": false, "integrations": false} {
		if reservedWorkspace(name) != want {
			t.Fatalf("%s: want %t", name, want)
		}
	}
}
