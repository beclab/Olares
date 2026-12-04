package systemrules

import (
	"reflect"
	"strings"
	"testing"
)

func TestReleaseCatalog(t *testing.T) {
	c, err := Decode(Release)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Digest) != 71 || len(c.Routes) != 3 || c.Sources["wizard"].SourceNamespace("user-space-alice") != "user-space-alice" || c.Sources["gateway"].SourceNamespace("user-space-bob") != "os-gateway" {
		t.Fatal("invalid release catalog")
	}
	for i, r := range c.Routes {
		if got := len(r.Rules()); got != []int{7, 2, 2}[i] {
			t.Fatalf("rule count %d for %s", got, r.Name)
		}
		if !reflect.DeepEqual(r.MeshRoute(nil)["methods"], r.Methods) {
			t.Fatal("projection changed methods")
		}
	}
	for _, tc := range [][2]string{{"9091", "65536"}, {"POST", "INVALID"}, {"/api/verify", "/*"}, {"activation-login", "activation-vault"}, {"os-gateway", "user-space-bob"}, {"app-gateway-proxy", "default"}, {`"sources": ["gateway"]`, `"sources": ["missing"]`}, {"revision", "extra"}} {
		if _, err := Decode(strings.Replace(Release, tc[0], tc[1], 1)); err == nil {
			t.Errorf("accepted %v", tc)
		}
	}
	if _, err := Decode(Release + "{}"); err == nil {
		t.Fatal("accepted trailing object")
	}
}
