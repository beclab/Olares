package middlewarerequest

import (
	"encoding/json"
	"strings"
	"testing"

	aprv1 "bytetrade.io/web3os/tapr/pkg/apis/apr/v1alpha1"
)

func pgRequest(user, db string, exts ...string) *aprv1.MiddlewareRequest {
	return &aprv1.MiddlewareRequest{Spec: aprv1.MiddlewareSpec{
		Middleware: aprv1.TypePostgreSQL,
		PostgreSQL: aprv1.PostgreSQL{
			User:      user,
			Databases: []aprv1.CitusDatabase{{Name: db, Extensions: exts}},
		},
	}}
}

func TestValidatePostgresRequest(t *testing.T) {
	for _, db := range []string{"appdb", "app-db", "1appdb"} {
		if err := validateRequest(pgRequest("pg_alice_app", db, "vector", "pg_trgm", "uuid-ossp", "pgvecto.rs")); err != nil {
			t.Fatalf("%q: %v", db, err)
		}
	}
	bad := []*aprv1.MiddlewareRequest{
		pgRequest("pg_alice_app", ""),
		pgRequest("pg_alice_app", `app"db`),
		pgRequest("pg_alice_app", strings.Repeat("a", 64)),
		pgRequest("pg_alice_app", "appdb", "vector; drop database x"),
		pgRequest("pg_alice_app", "appdb", `vector"`),
		pgRequest("pg_alice_app", "appdb", strings.Repeat("a", 64)),
	}
	for i, req := range bad {
		if err := validateRequest(req); err == nil {
			t.Errorf("case %d accepted: %+v", i, req.Spec.PostgreSQL)
		}
	}
}

func TestValidateSQLRequests(t *testing.T) {
	build := func(typ aprv1.MiddlewareType, user, db string) *aprv1.MiddlewareRequest {
		spec := aprv1.MiddlewareSpec{Middleware: typ}
		switch typ {
		case aprv1.TypeMariaDB:
			spec.MariaDB = aprv1.MariaDB{User: user, Databases: []aprv1.MariaDatabase{{Name: db}}}
		case aprv1.TypeMysql:
			spec.Mysql = aprv1.Mysql{User: user, Databases: []aprv1.MysqlDatabase{{Name: db}}}
		case aprv1.TypeClickHouse:
			spec.ClickHouse = aprv1.ClickHouse{User: user, Databases: []aprv1.ClickHouseDatabase{{Name: db}}}
		}
		return &aprv1.MiddlewareRequest{Spec: spec}
	}
	for _, typ := range []aprv1.MiddlewareType{aprv1.TypeMariaDB, aprv1.TypeMysql, aprv1.TypeClickHouse} {
		for _, db := range []string{"appdb", "app-db", "1appdb"} {
			if err := validateRequest(build(typ, "mysql-alice-app", db)); err != nil {
				t.Fatalf("%s %q: %v", typ, db, err)
			}
		}
		for _, c := range [][2]string{
			{"", "appdb"},
			{"a`b", "appdb"},
			{"user name", "appdb"},
			{strings.Repeat("a", 193), "appdb"},
			{"mysql-alice-app", "app.db"},
			{"mysql-alice-app", "app`db"},
			{"mysql-alice-app", ""},
		} {
			if err := validateRequest(build(typ, c[0], c[1])); err == nil {
				t.Errorf("%s: user=%q db=%q accepted", typ, c[0], c[1])
			}
		}
	}
}

func TestValidateElasticsearchRequest(t *testing.T) {
	build := func(index string) *aprv1.MiddlewareRequest {
		return &aprv1.MiddlewareRequest{Spec: aprv1.MiddlewareSpec{
			Middleware: aprv1.TypeElasticsearch,
			Elasticsearch: aprv1.Elasticsearch{
				User:    "es-alice-app",
				Indexes: []aprv1.ElasticsearchIndex{{Name: index}},
			},
		}}
	}
	// Names Elasticsearch judges itself are left to it, as before.
	for _, idx := range []string{"logs", "app-logs", "app_logs.v1", "1logs", "", "Logs", "a%61b", "a+b", strings.Repeat("a", 300)} {
		if err := validateRequest(build(idx)); err != nil {
			t.Fatalf("%q: %v", idx, err)
		}
	}
	for _, idx := range []string{"a,victim-ns-data", "a%2Cb", "a%2cb", "*", "logs*", "a%2A", "a/b", "a b", "a?b", "a#b", "a:b", "a%zz", "a\nb"} {
		if err := validateRequest(build(idx)); err == nil {
			t.Errorf("%q accepted", idx)
		}
	}
}

func TestESUserBodiesAreJSONEncoded(t *testing.T) {
	password := `p"w\d","roles":["superuser"]}`
	body, err := esPutUserBody(password)
	if err != nil {
		t.Fatal(err)
	}
	var user struct {
		Password string   `json:"password"`
		Roles    []string `json:"roles"`
	}
	if err := json.Unmarshal(body, &user); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	if user.Password != password || len(user.Roles) != 0 {
		t.Fatalf("got %+v from %s", user, body)
	}

	// A value that was a valid JSON string body keeps its escapes' meaning.
	body, err = esPutUserBody(`a\"b\u00e9\\`)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"password":"a\"bé\\","roles":[]}` {
		t.Fatalf("got %s", body)
	}
	if _, err := esPutUserBody("a\xffb"); err == nil {
		t.Fatal("invalid UTF-8 password was accepted")
	}

	body, err = esPutUserRoleBody(`role"x`)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"roles":["role\"x"]}` {
		t.Fatalf("got %s", body)
	}
}

func TestValidateIgnoresOtherMiddleware(t *testing.T) {
	req := &aprv1.MiddlewareRequest{Spec: aprv1.MiddlewareSpec{Middleware: aprv1.TypeRedis}}
	if err := validateRequest(req); err != nil {
		t.Fatal(err)
	}
}
