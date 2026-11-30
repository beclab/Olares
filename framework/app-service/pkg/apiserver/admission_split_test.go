package apiserver

import (
	"strings"
	"testing"

	"github.com/emicklei/go-restful/v3"
)

func TestAPIKeepsBusinessValidationWithoutAdmissionRoutes(t *testing.T) {
	c := restful.NewContainer()
	if err := addServiceToContainer(c, &Handler{}); err != nil {
		t.Fatal(err)
	}
	foundBindingValidation := false
	for _, service := range c.RegisteredWebServices() {
		for _, route := range service.Routes() {
			if strings.Contains(route.Path, "compute-resources/bindings/validate") {
				foundBindingValidation = true
				continue
			}
			if strings.HasSuffix(route.Path, "/inject") || strings.HasSuffix(route.Path, "/validate") {
				t.Errorf("admission route still registered by application API: %s", route.Path)
			}
		}
	}
	if !foundBindingValidation {
		t.Fatal("business compute binding validation API was removed")
	}
}
