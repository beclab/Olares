package preinstall

import (
	"strings"
	"testing"
)

func TestCheckSharedNotAfterPerUser(t *testing.T) {
	shared := func(name string, order int) orderedApp { return orderedApp{name, InstallScopeShared, order} }
	perUser := func(name string, order int) orderedApp { return orderedApp{name, InstallScopePerUser, order} }
	tests := []struct {
		name    string
		apps    []orderedApp
		wantErr bool
	}{
		{name: "shared before per-user", apps: []orderedApp{shared("model", 10), shared("gateway", 20), perUser("webui", 30)}},
		{name: "same order mixes scopes", apps: []orderedApp{perUser("webui", 10), shared("model", 10)}},
		{name: "only shared", apps: []orderedApp{shared("model", 20), shared("gateway", 10)}},
		{name: "only per-user", apps: []orderedApp{perUser("a", 20), perUser("b", 10)}},
		{name: "shared after per-user", apps: []orderedApp{perUser("webui", 10), shared("model", 20)}, wantErr: true},
		{name: "shared after the earliest per-user", apps: []orderedApp{shared("model", 10), perUser("webui", 20), shared("late", 30)}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkSharedNotAfterPerUser("declaration", tt.apps)
			if tt.wantErr != (err != nil) {
				t.Fatalf("checkSharedNotAfterPerUser() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// The bundle on the medium and the declaration written from it both refuse a
// shared app ordered after a per-user one, so the mistake fails the packaging
// rather than reaching a device.
func TestBundleAndDeclarationRefuseSharedAfterPerUser(t *testing.T) {
	bundle := decodeBundle(t, validBundleJSON)
	second := bundle.Apps[0]
	second.AppID, second.AppName, second.Chart, second.Artifacts = "second-id", "second", "charts/second-1.0.0.tgz", nil
	bundle.Apps[0].InstallScope, bundle.Apps[0].InstallOrder = InstallScopePerUser, 10
	second.InstallScope, second.InstallOrder = InstallScopeShared, 20
	bundle.Apps = append(bundle.Apps, second)
	if err := Validate(bundle); err == nil || !strings.Contains(err.Error(), "ordered after per-user") {
		t.Fatalf("Validate() error = %v, want the order refused", err)
	}

	declaration := &DeclarationV2{
		SchemaVersion: DeclarationSchemaVersion,
		Apps: []DeclarationAppV2{
			{AppID: "a", AppName: "webui", InstallScope: InstallScopePerUser, InstallOrder: 10, ChartSource: ChartSourceCatalog},
			{AppID: "b", AppName: "model", InstallScope: InstallScopeShared, InstallOrder: 20, ChartSource: ChartSourceCatalog},
		},
	}
	if err := ValidateDeclaration(declaration); err == nil || !strings.Contains(err.Error(), "ordered after per-user") {
		t.Fatalf("ValidateDeclaration() error = %v, want the order refused", err)
	}
	declaration.Apps[1].InstallOrder = 5
	if err := ValidateDeclaration(declaration); err != nil {
		t.Fatalf("ValidateDeclaration() error = %v", err)
	}
}
