package sqlident

import (
	"errors"
	"regexp"
	"strings"

	"github.com/lib/pq"
)

// chartIdentPattern matches a name supplied by an app chart before the
// platform composes it with a namespace. Hyphens and leading digits are kept
// for existing charts: the composed name always starts with the namespace and
// is quoted, and PostgreSQL replaces hyphens with underscores.
var chartIdentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,63}$`)

// sqlIdentPattern matches a name that is about to be placed in SQL.
// Hyphens are allowed: MySQL, MariaDB, and ClickHouse usernames are composed
// as user-owner-app, and MySQL database names keep hyphens from the namespace.
var sqlIdentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,192}$`)

// extensionPattern matches a PostgreSQL extension name such as uuid-ossp or
// pgvecto.rs. PostgreSQL truncates identifiers longer than 63 bytes.
var extensionPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,63}$`)

var errNUL = errors.New("sqlident: NUL byte")

// CheckIdent reports whether name is safe to accept from a chart as a
// database name or similar simple identifier.
func CheckIdent(name string) error {
	if strings.IndexByte(name, 0) >= 0 {
		return errNUL
	}
	if !chartIdentPattern.MatchString(name) {
		return errors.New("sqlident: invalid identifier")
	}
	return nil
}

// CheckSQLIdent reports whether name can be quoted into a DDL statement.
func CheckSQLIdent(name string) error {
	if strings.IndexByte(name, 0) >= 0 {
		return errNUL
	}
	if !sqlIdentPattern.MatchString(name) {
		return errors.New("sqlident: invalid sql identifier")
	}
	return nil
}

// QuotePostgresIdent quotes a PostgreSQL identifier.
func QuotePostgresIdent(name string) (string, error) {
	if err := CheckSQLIdent(name); err != nil {
		return "", err
	}
	return pq.QuoteIdentifier(name), nil
}

// QuotePostgresIdentForDrop quotes name without the pattern check. Drop
// statements use it so that objects whose names predate the check can still
// be removed. Only NUL is rejected, since no such object can exist.
func QuotePostgresIdentForDrop(name string) (string, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", errNUL
	}
	return pq.QuoteIdentifier(name), nil
}

// QuoteMySQLIdentForDrop is the MySQL and MariaDB counterpart of
// QuotePostgresIdentForDrop. Backslash is not special in MySQL identifiers.
func QuoteMySQLIdentForDrop(name string) (string, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", errNUL
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`", nil
}

// QuoteClickHouseIdentForDrop is the ClickHouse counterpart of
// QuotePostgresIdentForDrop. ClickHouse treats backslash as an escape inside
// backquoted identifiers, so it must be escaped along with the backquote.
func QuoteClickHouseIdentForDrop(name string) (string, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", errNUL
	}
	escaped := strings.NewReplacer(`\`, `\\`, "`", "\\`").Replace(name)
	return "`" + escaped + "`", nil
}

// CheckPostgresExtension reports whether name is a valid extension name.
func CheckPostgresExtension(name string) error {
	if !extensionPattern.MatchString(name) {
		return errors.New("sqlident: invalid extension name")
	}
	return nil
}

// QuotePostgresExtension quotes a PostgreSQL extension name.
func QuotePostgresExtension(name string) (string, error) {
	if err := CheckPostgresExtension(name); err != nil {
		return "", err
	}
	return pq.QuoteIdentifier(name), nil
}

// QuotePostgresLiteral quotes a PostgreSQL string literal and rejects NUL.
// lib/pq would otherwise truncate the value at the NUL.
func QuotePostgresLiteral(value string) (string, error) {
	if strings.IndexByte(value, 0) >= 0 {
		return "", errNUL
	}
	return pq.QuoteLiteral(value), nil
}

// QuoteMySQLIdent quotes a MySQL or MariaDB identifier.
func QuoteMySQLIdent(name string) (string, error) {
	return quoteBacktick(name)
}

// QuoteMySQLLiteral quotes a MySQL string for the default backslash-escape mode.
func QuoteMySQLLiteral(value string) (string, error) {
	return quoteBackslashString(value)
}

// QuoteClickHouseIdent quotes a ClickHouse identifier.
func QuoteClickHouseIdent(name string) (string, error) {
	return quoteBacktick(name)
}

// QuoteClickHouseLiteral quotes a ClickHouse string literal.
func QuoteClickHouseLiteral(value string) (string, error) {
	return quoteBackslashString(value)
}

func quoteBacktick(name string) (string, error) {
	if err := CheckSQLIdent(name); err != nil {
		return "", err
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`", nil
}

func quoteBackslashString(value string) (string, error) {
	if strings.IndexByte(value, 0) >= 0 {
		return "", errNUL
	}
	var b strings.Builder
	b.Grow(len(value) + 2)
	b.WriteByte('\'')
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\\', '\'':
			b.WriteByte('\\')
			b.WriteByte(value[i])
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case 0x1a:
			b.WriteString(`\Z`)
		default:
			b.WriteByte(value[i])
		}
	}
	b.WriteByte('\'')
	return b.String(), nil
}
