package postgres

import (
	"net/url"
	"strings"
	"testing"
)

func TestRolePasswordStaysOneLiteral(t *testing.T) {
	stmt, err := roleWithPasswordStmt("create", "app_user", "with login", "a'b\\c\nd")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stmt, "grant pg_") {
		t.Fatalf("password statement granted file roles: %s", stmt)
	}
	if !strings.Contains(stmt, `create role "app_user" with login password`) {
		t.Fatalf("statement = %s", stmt)
	}
	if strings.Contains(stmt, "a'b") {
		t.Fatalf("quote broke out of the literal: %s", stmt)
	}
	if !strings.Contains(stmt, `E'`) {
		t.Fatalf("backslash was not escaped as a postgres literal: %s", stmt)
	}
}

func TestExtensionStatement(t *testing.T) {
	cases := map[string]string{
		"pgvecto.rs":    `create extension if not exists "vectors" cascade`,
		"pgvector":      `create extension if not exists "vector" cascade`,
		"pg_trgm":       `create extension if not exists "pg_trgm" cascade`,
		"PG_TRGM":       `create extension if not exists "pg_trgm" cascade`,
		"uuid-ossp":     `create extension if not exists "uuid-ossp" cascade`,
		"earthdistance": `create extension if not exists "earthdistance" cascade`,
		"some.ext":      `create extension if not exists "some.ext" cascade`,
	}
	for in, want := range cases {
		got, err := extensionStatement(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != want {
			t.Fatalf("%q: statement = %s", in, got)
		}
	}
}

func TestExtensionStatementRejectsInjection(t *testing.T) {
	for _, in := range []string{
		"",
		"vector; drop database postgres",
		`vector" cascade; select 1; --`,
		"vector cascade",
		"vector\n",
		"a\x00b",
		strings.Repeat("a", 64),
	} {
		if stmt, err := extensionStatement(in); err == nil {
			t.Fatalf("%q was accepted: %s", in, stmt)
		}
	}
}

func TestDropStatementsAcceptAnyName(t *testing.T) {
	db, err := dropDatabaseStmt(`ns_app.db"x`)
	if err != nil || db != `drop database if exists "ns_app.db""x"` {
		t.Fatalf("drop database = %s, %v", db, err)
	}
	role, err := dropRoleStmt("pg-alice app")
	if err != nil || role != `drop role if exists "pg-alice app"` {
		t.Fatalf("drop role = %s, %v", role, err)
	}
	if _, err := dropDatabaseStmt("a\x00b"); err == nil {
		t.Fatal("NUL was accepted")
	}
}

func TestDSNUsesEncodedAppCredentials(t *testing.T) {
	admin := DSN("postgres", "admin-secret", "db.svc", 5432, "postgres")
	app := DSN("app_user", "p@ss'word", "db.svc", 5432, "app_db")
	if strings.Contains(app, "admin-secret") || strings.Contains(app, "postgres:admin") {
		t.Fatalf("script dsn used admin credentials: %s", app)
	}
	if strings.Contains(app, "p@ss'word") {
		t.Fatalf("password was interpolated raw: %s", app)
	}
	parsed, err := url.Parse(app)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.User.Username() != "app_user" {
		t.Fatalf("user = %s", parsed.User.Username())
	}
	password, ok := parsed.User.Password()
	if !ok || password != "p@ss'word" {
		t.Fatalf("password = %q ok=%v", password, ok)
	}
	if admin == app {
		t.Fatal("admin and app DSNs were identical")
	}

	// Percent escapes were decoded when the DSN was spliced together.
	parsed, err = url.Parse(DSN("app_user", "a%40b", "db.svc", 5432, "app%2Ddb"))
	if err != nil {
		t.Fatal(err)
	}
	if password, _ := parsed.User.Password(); password != "a@b" {
		t.Fatalf("password = %q", password)
	}
	if parsed.Path != "/app-db" {
		t.Fatalf("path = %q", parsed.Path)
	}
}
