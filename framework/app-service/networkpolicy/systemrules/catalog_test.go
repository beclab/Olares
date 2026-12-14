package systemrules

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestReleaseCatalog(t *testing.T) {
	c, err := Decode(Release())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Digest) != 71 || len(c.Routes) != 2 || c.Sources["wizard"].SourceNamespace("user-space-alice") != "user-space-alice" || c.Sources["desktop"].SourceNamespace("user-space-bob") != "user-space-bob" {
		t.Fatal("invalid release catalog")
	}
	for _, r := range c.Routes {
		if got := len(r.Rules()); got != 2 {
			t.Fatalf("rule count %d for %s", got, r.Name)
		}
		if !reflect.DeepEqual(r.MeshRoute(nil)["methods"], r.Methods) {
			t.Fatal("projection changed methods")
		}
	}
	for _, tc := range [][2]string{{"3000", "65536"}, {"POST", "INVALID"}, {"/server", "/*"}, {"activation-vault-preflight", "activation-vault"}, {`"tenant"`, `"user-space-bob"`}, {"bfl-wizard", "default"}, {`"wizard":{`, `"missing":{`}, {"revision", "extra"}} {
		if !strings.Contains(Release(), tc[0]) {
			t.Fatalf("missing mutation target %q", tc[0])
		}
		if _, err := Decode(strings.Replace(Release(), tc[0], tc[1], 1)); err == nil {
			t.Errorf("accepted %v", tc)
		}
	}
	if _, err := Decode(Release() + "{}"); err == nil {
		t.Fatal("accepted trailing object")
	}
}

func TestWithdrawStoredDedicatedAuthGrant(t *testing.T) {
	c, err := Decode(Release())
	if err != nil {
		t.Fatal(err)
	}
	want := len(c.Routes)
	c.Sources["gateway"] = Endpoint{Namespace: "os-gateway", Account: "app-gateway-proxy", Selector: map[string]string{"app": "gateway"}}
	c.Receivers["auth"] = Endpoint{Deployment: "authelia-backend", Account: "os-internal", Selector: map[string]string{"app": "authelia-backend"}}
	c.Routes = append(c.Routes, Route{Name: "activation-login", Service: "authelia-entry-verify", Port: 9092, PortName: "verify", Receiver: "auth", Parent: "authelia-entry-verify", MeshName: "authelia-entry-verify", Grant: "authelia-entry-verify", Sources: []string{"gateway"}, Paths: []string{"/api/verify"}, Methods: []string{"GET"}})
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Decode(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Routes) != want || !reflect.DeepEqual(restored.Routes, c.Routes[:want]) || restored.Digest == fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) {
		t.Fatal("stored dedicated Auth grant survived or reused the old immutable capability set")
	}
}
