// Package trafficpolicy compiles the built-in release profiles for Linkerd.
package trafficpolicy

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"text/template"

	"github.com/Masterminds/sprig/v3"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

var policies = rules.Derived(compileTemplates)

func compileTemplates() *template.Template {
	compiled := template.New("policies").Funcs(sprig.HermeticTxtFuncMap())
	for _, name := range rules.MeshNames() {
		source := rules.MeshManifest(name)
		if rules.UsesTemplate(name) {
			template.Must(compiled.New(name).Parse(source))
		}
	}
	return compiled
}

type Inputs struct {
	Namespace, Tenant, AutheliaAccount string
	ProviderCompatibility              bool
	SystemRoutes                       []map[string]any
}

// Templates returns only the policies a release can enroll in the receiving namespace.
func Templates(profile, source, target string) []string {
	return rules.ReleasePolicies(profile, source, target)
}

func Objects(name string, input Inputs) ([]unstructured.Unstructured, error) {
	if name == "nonce-mesh" || name == "bfl-api-mtls" {
		if input.AutheliaAccount != "os-internal" && input.AutheliaAccount != "authelia-backend" {
			return nil, fmt.Errorf("unexpected ServiceAccount for the existing Authelia backend")
		}
	}
	source := rules.MeshManifest(name)
	if source == "" {
		return nil, fmt.Errorf("unknown mesh policy %q", name)
	}
	if tmpl := policies().Lookup(name); tmpl != nil {
		var b bytes.Buffer
		if err := tmpl.Execute(&b, input); err != nil {
			return nil, err
		}
		source = b.String()
	}
	var objects []unstructured.Unstructured
	d := yaml.NewYAMLOrJSONDecoder(strings.NewReader(source), 4096)
	for {
		var o unstructured.Unstructured
		err := d.Decode(&o)
		if err == io.EOF {
			return objects, nil
		}
		if err != nil {
			return nil, err
		}
		if len(o.Object) != 0 {
			if err := platform.ValidateMeshObject(o); err != nil {
				return nil, err
			}
			objects = append(objects, o)
		}
	}
}
