package middlewarerequest

import (
	"strings"
	"testing"
)

func TestCreateUserSQLQuotesPassword(t *testing.T) {
	mysql, err := mysqlCreateUserSQL("app-user", `a'b\c`, false)
	if err != nil {
		t.Fatal(err)
	}
	if mysql != "CREATE USER IF NOT EXISTS `app-user` IDENTIFIED BY 'a''b\\\\c'" {
		t.Fatalf("mysql = %s", mysql)
	}
	if strings.Contains(mysql, `a'b`) {
		t.Fatalf("quote broke out: %s", mysql)
	}

	ch, err := clickHouseCreateUserSQL("app_user", "a'b\nc")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ch, "CREATE USER IF NOT EXISTS `app_user` IDENTIFIED WITH plaintext_password BY ") {
		t.Fatalf("clickhouse = %s", ch)
	}
	if strings.Contains(ch, "a'b") {
		t.Fatalf("quote broke out: %s", ch)
	}

	if _, err := mysqlCreateUserSQL("a`b", "secret", false); err == nil {
		t.Fatal("backtick user was accepted")
	}
}

func TestDropSQLAcceptsAnyName(t *testing.T) {
	for _, name := range []string{"ns_app-db", "ns_app.db", "ns_app db", strings.Repeat("a", 300)} {
		if _, err := mysqlDropDatabaseSQL(name); err != nil {
			t.Errorf("mysql drop database %q: %v", name, err)
		}
		if _, err := mysqlDropUserSQL(name); err != nil {
			t.Errorf("mysql drop user %q: %v", name, err)
		}
		if _, err := clickHouseDropDatabaseSQL(name); err != nil {
			t.Errorf("clickhouse drop database %q: %v", name, err)
		}
		if _, err := clickHouseDropUserSQL(name); err != nil {
			t.Errorf("clickhouse drop user %q: %v", name, err)
		}
	}
	got, err := mysqlDropDatabaseSQL("x`; DROP DATABASE y")
	if err != nil || got != "DROP DATABASE IF EXISTS `x``; DROP DATABASE y`" {
		t.Fatalf("mysql = %s, %v", got, err)
	}
	got, err = clickHouseDropDatabaseSQL(`x\`)
	if err != nil || got != "DROP DATABASE IF EXISTS `x\\\\`" {
		t.Fatalf("clickhouse = %s, %v", got, err)
	}
}

func TestCheckedDatabaseName(t *testing.T) {
	got, err := checkedDatabaseName("appdb", "app-ns_appdb")
	if err != nil {
		t.Fatal(err)
	}
	if got != "app-ns_appdb" {
		t.Fatalf("composed = %s", got)
	}
	if _, err := checkedDatabaseName("app-db", "app-ns_app-db"); err != nil {
		t.Fatalf("hyphenated chart database name was rejected: %v", err)
	}
	if _, err := checkedDatabaseName("app`db", "app-ns_app`db"); err == nil {
		t.Fatal("backtick chart database name was accepted")
	}
}
