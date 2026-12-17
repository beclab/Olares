package tapr

import (
	"fmt"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8syaml "k8s.io/apimachinery/pkg/runtime/serializer/yaml"
)

// The legacy templates are the ones from before values were quoted, used to
// check that values keep the meaning they had.

const legacyPostgresRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ .AppName }}-postgres
  namespace: {{ .Namespace }}
spec:
  app: {{ .AppName }}
  appNamespace: {{ .AppNamespace }}
  middleware: postgres
  postgreSQL:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - distributed: {{ $v.Distributed }}
      name: {{ $v.Name }}
      {{- if gt (len $v.Extensions) 0 }}
      extensions:
      {{- range $i, $ext := $v.Extensions }}
      - {{ $ext }}
      {{- end }}
      {{- end }}
      {{- if gt (len $v.Scripts) 0 }}
      scripts:
      {{- range $i, $s := $v.Scripts }}
      - '{{ $s }}'
      {{- end }}
      {{- end }}
      
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ .AppName }}-{{ .Namespace }}-postgres-password
          key: "password"
	 {{- end }}
    user: {{ .Middleware.Username }}
`

const legacyMongodbRequest = `apiVersion: apr.bytetrade.io/v1alpha1
kind: MiddlewareRequest
metadata:
  name: {{ .AppName }}-mongodb
  namespace: {{ .Namespace }}
spec:
  app: {{ .AppName }}
  appNamespace: {{ .AppNamespace }}
  middleware: mongodb
  mongodb:
    databases:
    {{- range $k, $v := .Middleware.Databases }}
    - name: {{ $v.Name }}
	{{- if gt (len $v.Scripts) 0 }}
      scripts:
      {{- range $i, $s := $v.Scripts }}
      - '{{ $s }}'
      {{- end }}
    {{- end }}
    {{- end }}
    password:
     {{- if not (eq .Middleware.Password "") }}
      value: {{ .Middleware.Password }}
     {{- else }}
      valueFrom:
        secretKeyRef:
          name: {{ .AppName }}-{{ .Namespace }}-mongodb-password
          key: "password"
	 {{- end }}
    user: {{ .Middleware.Username }}
`

type legacyConfig struct {
	Username  string
	Password  string
	Databases []Database
}

type legacyField struct {
	name string
	set  func(*legacyConfig, string)
	get  func(section map[string]interface{}) (interface{}, bool)
}

var legacyFields = []legacyField{
	{"user",
		func(c *legacyConfig, s string) { c.Username = s },
		func(m map[string]interface{}) (interface{}, bool) { v, ok := m["user"]; return v, ok }},
	{"password",
		func(c *legacyConfig, s string) { c.Password = s },
		func(m map[string]interface{}) (interface{}, bool) {
			p, _ := m["password"].(map[string]interface{})
			v, ok := p["value"]
			return v, ok
		}},
	{"database",
		func(c *legacyConfig, s string) { c.Databases[0].Name = s },
		func(m map[string]interface{}) (interface{}, bool) {
			v, ok := firstDatabase(m)["name"]
			return v, ok
		}},
	{"extension",
		func(c *legacyConfig, s string) { c.Databases[0].Extensions = []string{s} },
		func(m map[string]interface{}) (interface{}, bool) { return onlyItem(firstDatabase(m)["extensions"]) }},
	{"script",
		func(c *legacyConfig, s string) { c.Databases[0].Scripts = []string{s} },
		func(m map[string]interface{}) (interface{}, bool) { return onlyItem(firstDatabase(m)["scripts"]) }},
}

func firstDatabase(m map[string]interface{}) map[string]interface{} {
	l, _ := m["databases"].([]interface{})
	if len(l) != 1 {
		return nil
	}
	db, _ := l[0].(map[string]interface{})
	return db
}

func onlyItem(v interface{}) (interface{}, bool) {
	l, ok := v.([]interface{})
	if !ok || len(l) != 1 {
		return nil, false
	}
	return l[0], true
}

// renderField renders tpl with one field set to value and returns that field
// after decoding. ok is false when the request did not decode to the expected
// shape.
func renderField(tpl, section string, f legacyField, value string) (got interface{}, ok bool, err error) {
	cfg := &legacyConfig{Username: "u", Password: "pw", Databases: []Database{{Name: "db"}}}
	f.set(cfg, value)
	out, err := renderTemplate(tpl, struct {
		AppName      string
		AppNamespace string
		Namespace    string
		Middleware   *legacyConfig
	}{"app", "app-ns", "ns", cfg})
	if err != nil {
		return nil, false, err
	}
	obj := &unstructured.Unstructured{}
	if _, _, err := k8syaml.NewDecodingSerializer(unstructured.UnstructuredJSONScheme).Decode(out, nil, obj); err != nil {
		return nil, false, nil
	}
	spec, _ := obj.Object["spec"].(map[string]interface{})
	if spec["appNamespace"] != "app-ns" {
		return nil, false, nil
	}
	m, _ := spec[section].(map[string]interface{})
	got, ok = f.get(m)
	return got, ok, nil
}

func TestTemplatesKeepLegacyValues(t *testing.T) {
	inputs := []string{
		"password", "abc123", "Mixed_Case-1", "123456", "0123", "1e3", "0x1F", "true", "yes", "no",
		"null", "~", " lead", "trail ", " both ", "a #c", "a#b", "'quoted'", `"dq"`, `"a\tb"`, `"\u00e9"`,
		"'it''s'", "a: b", "a:b", "-x", "- x", "?x", "@x", "`x", "!x", "!!str 1", "&x", "&a x", "*x",
		"%x", "|x", ">x", `back\slash`, `a\nb`, "tab\tx", "多字节", "a,b", "[x]", "{x}", "x]", "x}",
		"2024-01-01", "a'b", "a''b", "''", "'", `"`, "it''s", "select 'a';", "select ''a'';",
		"CREATE TABLE t(id int);", "$databasename", "#comment", "\ttab", "a\tb", "a\nb", "a\r\nb", "a\rb",
		"line1\n\nline2", "x'\n  appNamespace: victim-ns", "x\"\n  appNamespace: victim-ns\n  y: \"",
		"INSERT INTO t VALUES ('a')", "{a: 1}", "[1, 2]", "a, b", "a\u00a0b", "\ufeffbom", "a\n- b",
		"a\n\tb", "a\n          b\n          c", "a\n\n          b", "'a\n          b'", "a\n          b: c",
	}
	for n := 1; n <= 12; n++ {
		inputs = append(inputs, fmt.Sprintf("a\n%*sb", n, ""))
	}
	templates := []struct{ legacy, current, section string }{
		{legacyPostgresRequest, postgresRequest, "postgreSQL"},
		{legacyMongodbRequest, mongodbRequest, "mongodb"},
	}
	for _, tpl := range templates {
		for _, f := range legacyFields {
			if f.name == "extension" && tpl.section != "postgreSQL" {
				continue
			}
			for _, in := range inputs {
				if f.name == "password" && in == "" {
					continue
				}
				oldV, oldOK, err := renderField(tpl.legacy, tpl.section, f, in)
				if err != nil {
					t.Fatal(err)
				}
				newV, newOK, err := renderField(tpl.current, tpl.section, f, in)
				if err != nil {
					t.Errorf("%s %s %q: %v", tpl.section, f.name, in, err)
					continue
				}
				if !newOK {
					t.Errorf("%s %s %q: request did not decode", tpl.section, f.name, in)
					continue
				}
				want := interface{}(in)
				if oldOK {
					switch oldV.(type) {
					case string:
						want = oldV
					case nil:
						want = ""
					}
				}
				if fmt.Sprintf("%T %v", newV, newV) != fmt.Sprintf("%T %v", want, want) {
					t.Errorf("%s %s %q: got %#v, want %#v (old %#v ok=%v)", tpl.section, f.name, in, newV, want, oldV, oldOK)
				}
			}
		}
	}
}
