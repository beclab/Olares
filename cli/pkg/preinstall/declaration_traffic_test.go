package preinstall

import (
	"reflect"
	"testing"
)

func TestCatalogOnlyDeclarationKeepsItsApp(t *testing.T) {
	useCatalogFixture(t)
	declaration, err := BuildDeclaration(BundleV1{}, ProfileSelections{}, catalogDeclarationApps())
	if err != nil {
		t.Fatal(err)
	}
	if len(declaration.Apps) != 1 || !reflect.DeepEqual(declaration.Apps, catalogApps) {
		t.Fatal("the catalog app must be declared even without a bundled chart")
	}
}
