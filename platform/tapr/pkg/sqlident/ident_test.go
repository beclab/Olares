package sqlident

import (
	"strings"
	"testing"
)

func TestQuoteIdentForDrop(t *testing.T) {
	cases := []struct {
		in, pg, mysql, ch string
	}{
		{"ns_app-db", `"ns_app-db"`, "`ns_app-db`", "`ns_app-db`"},
		{"a b.c", `"a b.c"`, "`a b.c`", "`a b.c`"},
		{`a"b`, `"a""b"`, "`a\"b`", "`a\"b`"},
		{"a`b", `"a` + "`" + `b"`, "`a``b`", "`a\\`b`"},
		{`a\`, `"a\"`, "`a\\`", "`a\\\\`"},
		{"x`; DROP DATABASE y; --", `"x` + "`" + `; drop database y; --"`, "`x``; DROP DATABASE y; --`", "`x\\`; DROP DATABASE y; --`"},
	}
	for _, c := range cases {
		if got, err := QuotePostgresIdentForDrop(c.in); err != nil || got != c.pg {
			t.Errorf("postgres %q = %s, %v; want %s", c.in, got, err, c.pg)
		}
		if got, err := QuoteMySQLIdentForDrop(c.in); err != nil || got != c.mysql {
			t.Errorf("mysql %q = %s, %v; want %s", c.in, got, err, c.mysql)
		}
		if got, err := QuoteClickHouseIdentForDrop(c.in); err != nil || got != c.ch {
			t.Errorf("clickhouse %q = %s, %v; want %s", c.in, got, err, c.ch)
		}
	}
	for _, quote := range []func(string) (string, error){QuotePostgresIdentForDrop, QuoteMySQLIdentForDrop, QuoteClickHouseIdentForDrop} {
		if _, err := quote("a\x00b"); err == nil {
			t.Error("NUL was accepted")
		}
	}
}

func TestCheckIdentRejectsUnsafeNames(t *testing.T) {
	cases := []string{
		"",
		strings.Repeat("a", 64),
		"a`b",
		`a\b`,
		"a'b",
		`a"b`,
		"a b",
		"a.b",
		"a;b",
		"a\nb",
		"a\x00b",
	}
	for _, name := range cases {
		if err := CheckIdent(name); err == nil {
			t.Fatalf("CheckIdent(%q) succeeded", name)
		}
	}
	for _, name := range []string{"app_db", "app-db", "1db", "businessHistory", strings.Repeat("a", 63)} {
		if err := CheckIdent(name); err != nil {
			t.Fatalf("CheckIdent(%q): %v", name, err)
		}
	}
}

func TestQuotePostgresLiteralIsOneLiteral(t *testing.T) {
	cases := map[string]string{
		"a'b":  `'a''b'`,
		`a\b`:  ` E'a\\b'`,
		"a\nb": "'a\nb'",
		"a''b": `'a''b'`,
	}
	for in, want := range cases {
		got, err := QuotePostgresLiteral(in)
		if err != nil {
			t.Fatalf("QuotePostgresLiteral(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("QuotePostgresLiteral(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := QuotePostgresLiteral("a\x00b"); err == nil {
		t.Fatal("NUL password was accepted")
	}
}

func TestQuoteMySQLAndClickHouse(t *testing.T) {
	ident, err := QuoteMySQLIdent("app-ns_db")
	if err != nil {
		t.Fatal(err)
	}
	if ident != "`app-ns_db`" {
		t.Fatalf("mysql ident = %q", ident)
	}
	if _, err := QuoteMySQLIdent("a`b"); err == nil {
		t.Fatal("backtick ident was accepted")
	}

	for in, want := range map[string]string{
		`a'b\c`:   `'a''b\\c'`,
		`a''b\nc`: "'a''b\\nc'",
		`a\'b\%_`: `'a''b\\%_'`,
		`a\Zb\qc`: "'a\x1ab" + "qc'",
	} {
		lit, err := QuoteMySQLLiteral(in, false)
		if err != nil {
			t.Fatal(err)
		}
		if lit != want {
			t.Errorf("mysql literal %q = %q, want %q", in, lit, want)
		}
	}
	if _, err := QuoteMySQLLiteral("a\x00b", false); err == nil {
		t.Fatal("NUL password was accepted")
	}

	chIdent, err := QuoteClickHouseIdent("app_user")
	if err != nil {
		t.Fatal(err)
	}
	if chIdent != "`app_user`" {
		t.Fatalf("clickhouse ident = %q", chIdent)
	}
	for in, want := range map[string]string{
		"a'b\nc":     `'a\'b\nc'`,
		`a\'b\x41\Z`: `'a\'bAZ'`,
		`a''b\`:      `'a\'\'b\\'`,
	} {
		chLit, err := QuoteClickHouseLiteral(in)
		if err != nil {
			t.Fatal(err)
		}
		if chLit != want {
			t.Errorf("clickhouse literal %q = %q, want %q", in, chLit, want)
		}
	}
}

func TestQuotePostgresIdent(t *testing.T) {
	got, err := QuotePostgresIdent("app_user")
	if err != nil {
		t.Fatal(err)
	}
	if got != `"app_user"` {
		t.Fatalf("postgres ident = %q", got)
	}
	if got, _ := QuotePostgresIdent("App_User"); got != `"app_user"` {
		t.Fatalf("postgres ident did not fold case: %q", got)
	}
	if _, err := QuotePostgresIdent("a b"); err == nil {
		t.Fatal("space ident was accepted")
	}
}
