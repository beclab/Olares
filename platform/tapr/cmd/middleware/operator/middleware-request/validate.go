package middlewarerequest

import (
	"fmt"

	aprv1 "bytetrade.io/web3os/tapr/pkg/apis/apr/v1alpha1"
	"bytetrade.io/web3os/tapr/pkg/sqlident"
	wes "bytetrade.io/web3os/tapr/pkg/workload/elasticsearch"
)

// validateRequest checks the fields that end up in SQL or in a middleware
// request path. The CRD schema does not constrain them, so every create or
// update must pass through here.
func validateRequest(req *aprv1.MiddlewareRequest) error {
	switch req.Spec.Middleware {
	case aprv1.TypePostgreSQL:
		for _, db := range req.Spec.PostgreSQL.Databases {
			if err := checkDatabaseName(db.Name); err != nil {
				return err
			}
			for _, ext := range db.Extensions {
				if err := sqlident.CheckPostgresExtension(ext); err != nil {
					return fmt.Errorf("postgres extension %q: %w", ext, err)
				}
			}
		}
	case aprv1.TypeMariaDB:
		return validateUserAndDatabases(req.Spec.MariaDB.User, mariaDatabaseNames(req.Spec.MariaDB.Databases))
	case aprv1.TypeMysql:
		return validateUserAndDatabases(req.Spec.Mysql.User, mysqlDatabaseNames(req.Spec.Mysql.Databases))
	case aprv1.TypeClickHouse:
		return validateUserAndDatabases(req.Spec.ClickHouse.User, clickHouseDatabaseNames(req.Spec.ClickHouse.Databases))
	case aprv1.TypeElasticsearch:
		for _, idx := range req.Spec.Elasticsearch.Indexes {
			if err := wes.CheckIndexName(idx.Name); err != nil {
				return fmt.Errorf("elasticsearch index %q: %w", idx.Name, err)
			}
		}
	}
	return nil
}

func validateUserAndDatabases(user string, dbs []string) error {
	if err := sqlident.CheckSQLIdent(user); err != nil {
		return fmt.Errorf("user %q: %w", user, err)
	}
	for _, name := range dbs {
		if err := checkDatabaseName(name); err != nil {
			return err
		}
	}
	return nil
}

func checkDatabaseName(name string) error {
	if err := sqlident.CheckIdent(name); err != nil {
		return fmt.Errorf("database name %q: %w", name, err)
	}
	return nil
}

func mariaDatabaseNames(dbs []aprv1.MariaDatabase) []string {
	names := make([]string, 0, len(dbs))
	for _, db := range dbs {
		names = append(names, db.Name)
	}
	return names
}

func mysqlDatabaseNames(dbs []aprv1.MysqlDatabase) []string {
	names := make([]string, 0, len(dbs))
	for _, db := range dbs {
		names = append(names, db.Name)
	}
	return names
}

func clickHouseDatabaseNames(dbs []aprv1.ClickHouseDatabase) []string {
	names := make([]string, 0, len(dbs))
	for _, db := range dbs {
		names = append(names, db.Name)
	}
	return names
}
