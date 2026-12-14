package rules

import "testing"

func TestReceiverBoundaries(t *testing.T) {
	for _, name := range []string{"empty", "unknown", "wider", "duplicate", "cross-entry", "prefix", "method", "narrow"} {
		g := ReleaseReceivers()
		switch name {
		case "empty":
			delete(g, "files-client")
		case "unknown":
			g["files-admin"] = []Operation{}
		case "wider":
			g["desktop-settings"][0].Path = "/"
		case "duplicate":
			g["files-client"] = append(g["files-client"], g["files-client"][0])
		case "cross-entry":
			g["files-share"] = g["files-private"]
		case "prefix":
			g["desktop-settings"][0].PathType = "PathPrefix"
		case "method":
			g["integration-space-account"][0].Method = "GET"
		case "narrow":
			g["files-share"] = []Operation{}
			g["desktop-settings"] = g["desktop-settings"][:1]
		}
		if ok := g.Validate() == nil; ok != (name == "narrow") {
			t.Errorf("validation for %s: %v", name, ok)
		}
	}
}
