package helm

import (
	"bufio"
	"bytes"
	"fmt"
	"io"

	"helm.sh/helm/v3/pkg/postrender"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

// Router 1.1.x asks for TokenRequest on every account but uses only default.
// Narrow the legacy chart before Helm records it, including on scale/upgrade.
type routerRenderer struct{ previous postrender.PostRenderer }

func releaseRenderer(namespace, name string, previous postrender.PostRenderer) postrender.PostRenderer {
	if namespace != "router-shared" || name != "router" {
		return previous
	}
	return routerRenderer{previous}
}

func (r routerRenderer) Run(in *bytes.Buffer) (*bytes.Buffer, error) {
	if r.previous != nil {
		next, err := r.previous.Run(in)
		if err != nil {
			return nil, err
		}
		in = next
	}
	reader := kyaml.NewYAMLReader(bufio.NewReader(in))
	var out bytes.Buffer
	for {
		doc, err := reader.Read()
		if err == io.EOF {
			return &out, nil
		}
		if err != nil {
			return nil, err
		}
		var meta metav1.PartialObjectMetadata
		if err := yaml.Unmarshal(doc, &meta); err != nil {
			return nil, err
		}
		if meta.APIVersion == rbac.SchemeGroupVersion.String() && meta.Kind == "Role" && meta.Name == "router-tokenrequest" {
			var role rbac.Role
			if err := yaml.UnmarshalStrict(doc, &role); err != nil {
				return nil, err
			}
			if role.Namespace != "" && role.Namespace != "router-shared" {
				return nil, fmt.Errorf("unexpected Router token namespace")
			}
			for i, rule := range role.Rules {
				if len(rule.Resources) == 1 && rule.Resources[0] == "serviceaccounts/token" && len(rule.APIGroups) == 1 && rule.APIGroups[0] == "" && len(rule.Verbs) == 1 && rule.Verbs[0] == "create" && len(rule.ResourceNames) == 0 {
					role.Rules[i].ResourceNames = []string{"default"}
				}
			}
			doc, err = yaml.Marshal(&role)
			if err != nil {
				return nil, err
			}
		}
		out.WriteString("---\n")
		out.Write(doc)
		out.WriteByte('\n')
	}
}
