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
	return quotePostgresFolded(name), nil
}

// QuotePostgresIdentForDrop quotes name without the pattern check. Drop
// statements use it so that objects whose names predate the check can still
// be removed. Only NUL is rejected, since no such object can exist. A name
// that was read as one identifier when spliced in unquoted names the same
// object as it did then.
func QuotePostgresIdentForDrop(name string) (string, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", errNUL
	}
	if decoded, ok := decodePostgresIdent(name); ok {
		return pq.QuoteIdentifier(decoded), nil
	}
	return quotePostgresFolded(name), nil
}

// quotePostgresFolded quotes name after folding ASCII upper case, the way
// PostgreSQL resolved these names when they were written unquoted, so the
// statements still address the same objects.
func quotePostgresFolded(name string) string {
	return pq.QuoteIdentifier(asciiLower(name))
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// QuoteMySQLIdentForDrop is the MySQL and MariaDB counterpart of
// QuotePostgresIdentForDrop. Backslash is not special in MySQL identifiers.
// Names used to be written between backticks unescaped, so a name whose
// backticks are all doubled is written as it was.
func QuoteMySQLIdentForDrop(name string) (string, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", errNUL
	}
	if backticksPaired(name) {
		return "`" + name + "`", nil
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
	return quotePostgresFolded(name), nil
}

// Passwords used to be written between single quotes unescaped. The literal
// functions below first decode a value the way the server read that literal,
// so values that worked keep their meaning, then quote the result. Values
// that were not read as one literal are taken verbatim.

// QuotePostgresLiteral quotes a PostgreSQL string literal and rejects NUL.
// lib/pq would otherwise truncate the value at the NUL.
func QuotePostgresLiteral(value string) (string, error) {
	if strings.IndexByte(value, 0) >= 0 {
		return "", errNUL
	}
	if decoded, ok := decodePostgresLiteral(value); ok {
		value = decoded
	}
	return pq.QuoteLiteral(value), nil
}

var (
	mysqlEscapes = map[byte]string{
		'0': "\x00", 'b': "\b", 'n': "\n", 'r': "\r", 't': "\t", 'Z': "\x1a",
		'%': `\%`, '_': `\_`,
	}
	clickHouseEscapes = map[byte]string{
		'0': "\x00", 'a': "\a", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v",
	}
)

// decodeBackslashBody reads s as the body of a ClickHouse string literal.
// Unlisted escapes stand for the escaped character itself.
func decodeBackslashBody(s string, escapes map[byte]string, hexEscape bool) (string, bool) {
	if !strings.ContainsAny(s, `\'`) {
		return s, true
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if i+1 >= len(s) {
				return "", false
			}
			i++
			c := s[i]
			if hexEscape && c == 'x' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
				b.WriteByte(unhex(s[i+1])<<4 | unhex(s[i+2]))
				i += 2
			} else if e, ok := escapes[c]; ok {
				b.WriteString(e)
			} else {
				b.WriteByte(c)
			}
		case '\'':
			if i+1 >= len(s) || s[i+1] != '\'' {
				return "", false
			}
			i++
			b.WriteByte('\'')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String(), true
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c <= 'F':
		return c - 'A' + 10
	default:
		return c - 'a' + 10
	}
}

// QuoteMySQLIdent quotes a MySQL or MariaDB identifier.
func QuoteMySQLIdent(name string) (string, error) {
	return quoteBacktick(name)
}

// QuoteMySQLLiteral quotes a MySQL or MariaDB string literal. Quotes are
// doubled rather than backslash-escaped so the literal stays closed under
// NO_BACKSLASH_ESCAPES as well.
func QuoteMySQLLiteral(value string, mariadb bool) (string, error) {
	if strings.IndexByte(value, 0) >= 0 {
		return "", errNUL
	}
	if decoded, ok := decodeMySQLLiteral(value, mariadb); ok {
		value = decoded
	}
	return quoteBackslashString(value, "''"), nil
}

// QuoteClickHouseIdent quotes a ClickHouse identifier.
func QuoteClickHouseIdent(name string) (string, error) {
	return quoteBacktick(name)
}

// QuoteClickHouseLiteral quotes a ClickHouse string literal.
func QuoteClickHouseLiteral(value string) (string, error) {
	if strings.IndexByte(value, 0) >= 0 {
		return "", errNUL
	}
	if decoded, ok := decodeBackslashBody(value, clickHouseEscapes, true); ok {
		value = decoded
	}
	return quoteBackslashString(value, `\'`), nil
}

func quoteBacktick(name string) (string, error) {
	if err := CheckSQLIdent(name); err != nil {
		return "", err
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`", nil
}

func quoteBackslashString(value, quote string) string {
	var b strings.Builder
	b.Grow(len(value) + 2)
	b.WriteByte('\'')
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\'':
			b.WriteString(quote)
		case '\\':
			b.WriteString(`\\`)
		case 0:
			b.WriteString(`\0`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		default:
			b.WriteByte(value[i])
		}
	}
	b.WriteByte('\'')
	return b.String()
}
