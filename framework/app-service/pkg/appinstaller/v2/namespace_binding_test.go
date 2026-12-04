package v2

import (
	"maps"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSharedSubchartNamespaceCannotBeReassigned(t *testing.T) {
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "data-shared"}}
	if err := bindSubchartNamespace(ns, "notes", "alice", true, true); err != nil {
		t.Fatal(err)
	}
	if err := bindSubchartNamespace(ns, "notes", "bob", true, false); err != nil {
		t.Fatal(err)
	}
	if ns.Labels[constants.ApplicationInstallUserLabel] != "alice" {
		t.Fatal(ns.Labels)
	}
	before := maps.Clone(ns.Labels)
	for _, shared := range []bool{false, true} {
		if err := bindSubchartNamespace(ns, "photos", "bob", shared, false); err == nil || !maps.Equal(before, ns.Labels) {
			t.Fatalf("shared=%v relabelled namespace: %v", shared, ns.Labels)
		}
	}
	unowned := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "data-shared"}}
	if err := bindSubchartNamespace(unowned, "photos", "bob", true, false); err == nil || unowned.Labels != nil {
		t.Fatal("adopted existing unowned namespace")
	}
}
