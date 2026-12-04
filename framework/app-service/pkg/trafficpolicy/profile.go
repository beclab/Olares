// Package trafficpolicy compiles the built-in release profiles for Linkerd.
package trafficpolicy

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"strings"
	"text/template"

	"github.com/Masterminds/sprig/v3"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

//go:embed policies/*.tmpl policies/*.yaml
var sources embed.FS

var policies = template.Must(template.New("policies").Funcs(sprig.HermeticTxtFuncMap()).
	Funcs(template.FuncMap{"gatewayVerifyMethods": frameworkmesh.GatewayVerifyMethods}).ParseFS(sources, "policies/*.tmpl"))

type Inputs struct {
	Namespace, Tenant, AutheliaAccount string
	ProviderCompatibility              bool
}

// Templates returns only the policies a release can enroll in the receiving namespace.
func Templates(profile, source, target string) []string {
	tenant, tenantScope := strings.CutPrefix(source, "user-space-")
	if profile == "os-framework" && source == profile {
		switch target {
		case "os-protected":
			return []string{"integration_mesh", "infisical_mesh"}
		case "os-gateway":
			return []string{"access-internal-gateway", "l4-mtls-channel"}
		}
	}
	if !tenantScope || tenant == "" {
		return nil
	}
	switch profile {
	case "launcher":
		switch target {
		case source:
			return []string{"bfl-api-mtls"}
		case "os-framework":
			return []string{"bfl-app-list-mtls", "bfl-tenant-api-mtls", "bfl-vault-rpc-mtls"}
		}
	case "systemserver":
		if target == "user-system-"+tenant {
			return []string{"nonce-mesh", "activation-mesh"}
		}
	case "system-apps":
		if target == source {
			return []string{"control-hub-frontend-mesh", "files-frontend-mesh", "market-frontend-mesh"}
		}
	case "infisical":
		if target == "os-protected" {
			return []string{"provider-mesh"}
		}
	}
	return nil
}

func Objects(name string, input Inputs) ([]unstructured.Unstructured, error) {
	if name == "nonce-mesh" || name == "bfl-api-mtls" {
		if input.AutheliaAccount != "os-internal" && input.AutheliaAccount != "authelia-backend" {
			return nil, fmt.Errorf("unexpected ServiceAccount for the existing Authelia backend")
		}
	}
	var raw []byte
	if tmpl := policies.Lookup(name + ".tmpl"); tmpl != nil {
		var b bytes.Buffer
		if err := tmpl.Execute(&b, input); err != nil {
			return nil, err
		}
		raw = b.Bytes()
	} else {
		var err error
		raw, err = sources.ReadFile("policies/" + name + ".yaml")
		if err != nil {
			return nil, err
		}
	}
	var objects []unstructured.Unstructured
	d := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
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
			objects = append(objects, o)
		}
	}
}
