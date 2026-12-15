package tapr

import "testing"

func TestRejectMiddlewareNamespaceOverride(t *testing.T) {
	for _, ns := range []string{"user-system-bob", "os-framework", ""} {
		if err := Apply(&Middleware{}, nil, "notes", "notes-alice", ns, "alice", nil); err == nil {
			t.Fatal(ns)
		}
	}
}
