package middlewarerequest

import (
	"fmt"

	"bytetrade.io/web3os/tapr/pkg/sqlident"
)

func mysqlCreateUserSQL(user, password string, mariadb bool) (string, error) {
	u, err := sqlident.QuoteMySQLIdent(user)
	if err != nil {
		return "", err
	}
	p, err := sqlident.QuoteMySQLLiteral(password, mariadb)
	if err != nil {
		return "", err
	}
	return "CREATE USER IF NOT EXISTS " + u + " IDENTIFIED BY " + p, nil
}

func mysqlCreateDatabaseSQL(name string) (string, error) {
	ident, err := sqlident.QuoteMySQLIdent(name)
	if err != nil {
		return "", err
	}
	return "CREATE DATABASE IF NOT EXISTS " + ident, nil
}

func mysqlGrantSQL(dbName, user string) (string, error) {
	db, err := sqlident.QuoteMySQLIdent(dbName)
	if err != nil {
		return "", err
	}
	u, err := sqlident.QuoteMySQLIdent(user)
	if err != nil {
		return "", err
	}
	return "GRANT ALL PRIVILEGES ON " + db + ".* TO " + u, nil
}

func mysqlDropUserSQL(user string) (string, error) {
	ident, err := sqlident.QuoteMySQLIdentForDrop(user)
	if err != nil {
		return "", err
	}
	return "DROP USER IF EXISTS " + ident, nil
}

func mysqlDropDatabaseSQL(name string) (string, error) {
	ident, err := sqlident.QuoteMySQLIdentForDrop(name)
	if err != nil {
		return "", err
	}
	return "DROP DATABASE IF EXISTS " + ident, nil
}

func clickHouseCreateUserSQL(user, password string) (string, error) {
	u, err := sqlident.QuoteClickHouseIdent(user)
	if err != nil {
		return "", err
	}
	p, err := sqlident.QuoteClickHouseLiteral(password)
	if err != nil {
		return "", err
	}
	return "CREATE USER IF NOT EXISTS " + u + " IDENTIFIED WITH plaintext_password BY " + p, nil
}

func clickHouseCreateDatabaseSQL(name string) (string, error) {
	ident, err := sqlident.QuoteClickHouseIdent(name)
	if err != nil {
		return "", err
	}
	return "CREATE DATABASE IF NOT EXISTS " + ident, nil
}

func clickHouseGrantSQL(dbName, user string) (string, error) {
	db, err := sqlident.QuoteClickHouseIdent(dbName)
	if err != nil {
		return "", err
	}
	u, err := sqlident.QuoteClickHouseIdent(user)
	if err != nil {
		return "", err
	}
	return "GRANT ALL ON " + db + ".* TO " + u, nil
}

func clickHouseDropUserSQL(user string) (string, error) {
	ident, err := sqlident.QuoteClickHouseIdentForDrop(user)
	if err != nil {
		return "", err
	}
	return "DROP USER IF EXISTS " + ident, nil
}

func clickHouseDropDatabaseSQL(name string) (string, error) {
	ident, err := sqlident.QuoteClickHouseIdentForDrop(name)
	if err != nil {
		return "", err
	}
	return "DROP DATABASE IF EXISTS " + ident, nil
}

func checkedDatabaseName(chartName, composed string) (string, error) {
	if err := sqlident.CheckIdent(chartName); err != nil {
		return "", fmt.Errorf("database name %q: %w", chartName, err)
	}
	return composed, nil
}
