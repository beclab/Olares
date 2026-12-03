package tapr

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8syaml "k8s.io/apimachinery/pkg/runtime/serializer/yaml"
)

func TestPasswordRenderedAsYAMLScalar(t *testing.T) {
	raw := "a: b\nclickhouse: pwned"
	out, err := GenMiddleRequest(RequestParams{
		MiddlewareType: TypePostgreSQL,
		AppName:        "app",
		AppNamespace:   "app-ns",
		Namespace:      "ns",
		Username:       "app_user",
		Password:       raw,
		Middleware: &Middleware{
			Postgres: &PostgresConfig{
				Databases: []Database{{Name: "db"}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "\nclickhouse:") {
		t.Fatalf("password newline became a YAML key:\n%s", out)
	}

	var doc map[string]interface{}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, out)
	}
	spec := doc["spec"].(map[string]interface{})
	if _, ok := spec["clickhouse"]; ok {
		t.Fatalf("decoded spec gained a clickhouse key: %#v", spec)
	}
	pg := spec["postgreSQL"].(map[string]interface{})
	password := pg["password"].(map[string]interface{})
	if password["value"] != raw {
		t.Fatalf("password = %#v", password["value"])
	}
}

func decodeRequest(t *testing.T, out []byte) map[string]interface{} {
	t.Helper()
	decoder := k8syaml.NewDecodingSerializer(unstructured.UnstructuredJSONScheme)
	obj := &unstructured.Unstructured{}
	if _, _, err := decoder.Decode(out, nil, obj); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	return obj.Object["spec"].(map[string]interface{})
}

func TestScriptsCannotInjectSpecFields(t *testing.T) {
	scripts := []string{
		"x'\n  appNamespace: victim-ns\n  postgreSQL:\n    databases:\n    - name: db\n      scripts:\n      - 'y",
		"INSERT INTO t VALUES ('a')",
		"x\"\n  appNamespace: victim-ns\n  y: \"",
	}
	out, err := GenMiddleRequest(RequestParams{
		MiddlewareType: TypePostgreSQL,
		AppName:        "app",
		AppNamespace:   "app-ns",
		Namespace:      "ns",
		Username:       "u",
		Middleware: &Middleware{Postgres: &PostgresConfig{
			Databases: []Database{{Name: "db", Extensions: []string{"ext'\n  appNamespace: victim-ns"}, Scripts: scripts}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	spec := decodeRequest(t, out)
	if spec["appNamespace"] != "app-ns" {
		t.Fatalf("appNamespace = %#v\n%s", spec["appNamespace"], out)
	}
	db := spec["postgreSQL"].(map[string]interface{})["databases"].([]interface{})[0].(map[string]interface{})
	got := db["scripts"].([]interface{})
	if len(got) != len(scripts) {
		t.Fatalf("scripts = %#v", got)
	}
	for i := range scripts {
		if got[i] != scripts[i] {
			t.Fatalf("scripts[%d] = %q, want %q", i, got[i], scripts[i])
		}
	}
}

func TestYAMLQuoteRoundTrip(t *testing.T) {
	inputs := []string{
		"plain", "", "a: b", "- x", "'single'", `"double"`, `back\slash`,
		"tab\tnl\ncr\r", "\x00\x1f", "del\x7f", "nel\u0085", "c1\u0090",
		"bom\ufeff", "nonchar\ufffe\uffff", "ls\u2028ps\u2029", "<&>", "中文😀",
		"true", "null", "123", "#comment", "{a: 1}",
	}
	for _, in := range inputs {
		out, err := GenMiddleRequest(RequestParams{
			MiddlewareType: TypePostgreSQL,
			AppName:        "app",
			AppNamespace:   "app-ns",
			Namespace:      "ns",
			Username:       in,
			Password:       in,
			Middleware: &Middleware{Postgres: &PostgresConfig{
				Databases: []Database{{Name: in, Scripts: []string{in}}},
			}},
		})
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		pg := decodeRequest(t, out)["postgreSQL"].(map[string]interface{})
		if pg["user"] != in {
			t.Errorf("user: got %q want %q", pg["user"], in)
		}
		if pw := pg["password"].(map[string]interface{})["value"]; in != "" && pw != in {
			t.Errorf("password: got %q want %q", pw, in)
		}
		db := pg["databases"].([]interface{})[0].(map[string]interface{})
		if db["name"] != in {
			t.Errorf("db name: got %q want %q", db["name"], in)
		}
		if s := db["scripts"].([]interface{})[0]; s != in {
			t.Errorf("script: got %q want %q", s, in)
		}
	}
}

func TestYAMLQuoteRejectsInvalidUTF8(t *testing.T) {
	_, err := GenMiddleRequest(RequestParams{
		MiddlewareType: TypePostgreSQL,
		AppName:        "app",
		AppNamespace:   "app-ns",
		Namespace:      "ns",
		Username:       "u",
		Password:       "a\xffb",
		Middleware:     &Middleware{Postgres: &PostgresConfig{Databases: []Database{{Name: "db"}}}},
	})
	if err == nil {
		t.Fatal("expected error for invalid UTF-8")
	}
}

func TestAllMiddlewareTemplatesDecode(t *testing.T) {
	evil := "x'\"\n  appNamespace: victim-ns"
	cases := []struct {
		typ MiddlewareType
		mw  *Middleware
	}{
		{TypePostgreSQL, &Middleware{Postgres: &PostgresConfig{Databases: []Database{{Name: evil, Extensions: []string{evil}, Scripts: []string{evil}}}}}},
		{TypeRedis, &Middleware{Redis: &RedisConfig{Namespace: evil}}},
		{TypeMongoDB, &Middleware{MongoDB: &MongodbConfig{Databases: []Database{{Name: evil, Scripts: []string{evil}}}}}},
		{TypeMariaDB, &Middleware{MariaDB: &MariaDBConfig{Databases: []Database{{Name: evil}}}}},
		{TypeMySQL, &Middleware{MySQL: &MySQLConfig{Databases: []Database{{Name: evil}}}}},
		{TypeMinio, &Middleware{Minio: &MinioConfig{Buckets: []Bucket{{Name: evil}}}}},
		{TypeRabbitMQ, &Middleware{RabbitMQ: &RabbitMQConfig{VHosts: []VHost{{Name: evil}}}}},
		{TypeElasticsearch, &Middleware{Elasticsearch: &ElasticsearchConfig{Indexes: []Index{{Name: evil}}}}},
		{TypeClickHouse, &Middleware{ClickHouse: &ClickHouseConfig{Databases: []Database{{Name: evil}}}}},
		{TypeNats, &Middleware{Nats: &NatsConfig{
			Subjects: []Subject{{
				Name:       evil,
				Permission: Permission{Pub: evil, Sub: evil},
				Export:     []Permission{{AppName: evil, Pub: evil, Sub: evil}},
			}},
			Refs: []Ref{{AppName: evil, AppNamespace: evil, Subjects: []RefSubject{{Name: evil, Pub: evil, Sub: evil}}}},
		}}},
	}
	for _, c := range cases {
		for _, password := range []string{"", evil} {
			out, err := GenMiddleRequest(RequestParams{
				MiddlewareType: c.typ,
				AppName:        "app",
				AppNamespace:   "app-ns",
				Namespace:      "ns",
				Username:       evil,
				Password:       password,
				Middleware:     c.mw,
			})
			if err != nil {
				t.Fatalf("%s: %v", c.typ, err)
			}
			if spec := decodeRequest(t, out); spec["appNamespace"] != "app-ns" {
				t.Fatalf("%s: appNamespace = %#v\n%s", c.typ, spec["appNamespace"], out)
			}
		}
	}
}
