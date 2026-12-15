package appinstaller

import (
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"testing"
)

func TestFilesCleanupRejectsForeignPaths(t *testing.T) {
	h := &HelmOps{ctx: t.Context(), app: &appcfg.ApplicationConfig{OwnerName: "alice", AppName: "notes"}}
	for _, dir := range []string{"", "..", "/", "other", "notes/../other", "/notes/"} {
		if err := h.ClearData(nil, []string{"notes", dir}); err == nil || err.Error() != "refusing cleanup outside the release directory" {
			t.Fatalf("unexpected result for %q: %v", dir, err)
		}
	}
	if err := h.clearDirectory([]string{"notes"}, "../other", true); err == nil || err.Error() != "invalid cleanup node" {
		t.Fatal(err)
	}
	if err := h.ClearData(nil, nil); err != nil {
		t.Fatal(err)
	}
}
