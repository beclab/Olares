package sqlident

import (
	"strings"
	"unicode/utf8"
)

// Values used to be spliced into statements unescaped. The readers in this
// file take a value the way the server's lexer took it there, so values that
// worked keep their meaning: a literal is decoded only when the old statement
// read the whole value as that one literal, followed by nothing but
// whitespace, comments and empty statements. They follow PostgreSQL 16+ with
// standard_conforming_strings on, and MySQL 8.0 and MariaDB 10.6 without
// NO_BACKSLASH_ESCAPES.

func isPGSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	}
	return false
}

func isPGHorizSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\f' || c == '\v'
}

func isNewline(c byte) bool {
	return c == '\n' || c == '\r'
}

// lineEnd returns the index of the first byte of s[i:] that is in ends, or
// len(s).
func lineEnd(s string, i int, ends string) int {
	if j := strings.IndexAny(s[i:], ends); j >= 0 {
		return i + j
	}
	return len(s)
}

// pgSkip skips whitespace and comments, and semicolons when semicolons is
// set, from i. ok is false for an unterminated block comment.
func pgSkip(s string, i int, semicolons bool) (int, bool) {
	for i < len(s) {
		switch {
		case isPGSpace(s[i]), semicolons && s[i] == ';':
			i++
		case strings.HasPrefix(s[i:], "--"):
			i = lineEnd(s, i, "\n\r")
		case strings.HasPrefix(s[i:], "/*"):
			end, ok := pgBlockCommentEnd(s, i)
			if !ok {
				return i, false
			}
			i = end
		default:
			return i, true
		}
	}
	return i, true
}

// pgBlockCommentEnd returns the index after the block comment at i.
// PostgreSQL block comments nest.
func pgBlockCommentEnd(s string, i int) (int, bool) {
	depth := 0
	for i < len(s) {
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(s[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i, true
			}
		default:
			i++
		}
	}
	return i, false
}

// pgString reads the standard-conforming string literal at s[0], including
// literals continued across whitespace that contains a newline.
func pgString(s string) (string, int, bool) {
	var b strings.Builder
	for i := 1; i < len(s); {
		if s[i] != '\'' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '\'' {
			b.WriteByte('\'')
			i += 2
			continue
		}
		if next, ok := pgContinuation(s, i+1); ok {
			i = next + 1
			continue
		}
		return b.String(), i + 1, true
	}
	return "", 0, false
}

// pgContinuation reports whether the literal that closed just before i goes
// on: horizontal whitespace or comments, a newline, more whitespace or
// comments that end in a newline, then a quote, whose index it returns.
func pgContinuation(s string, i int) (int, bool) {
	for i < len(s) {
		if isPGHorizSpace(s[i]) {
			i++
		} else if strings.HasPrefix(s[i:], "--") {
			i = lineEnd(s, i, "\n\r")
		} else {
			break
		}
	}
	if i >= len(s) || !isNewline(s[i]) {
		return 0, false
	}
	for i++; i < len(s); {
		if isPGSpace(s[i]) {
			i++
		} else if end := lineEnd(s, i, "\n\r"); strings.HasPrefix(s[i:], "--") && end < len(s) {
			i = end + 1
		} else {
			break
		}
	}
	if i < len(s) && s[i] == '\'' {
		return i, true
	}
	return 0, false
}

// decodePostgresLiteral reads value as it was read between the quotes of
// '%s' at the end of a statement.
func decodePostgresLiteral(value string) (string, bool) {
	s := "'" + value + "'"
	decoded, end, ok := pgString(s)
	if !ok {
		return "", false
	}
	if end, ok = pgSkip(s, end, true); !ok || end != len(s) {
		return "", false
	}
	return decoded, true
}

func isPGIdentStart(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_' || c >= 0x80
}

func isPGIdentCont(c byte) bool {
	return isPGIdentStart(c) || '0' <= c && c <= '9' || c == '$'
}

// decodePostgresIdent reads s as it was read when spliced into a statement
// unquoted: one identifier, optionally surrounded by whitespace and comments.
// Unquoted identifiers are folded to lower case.
func decodePostgresIdent(s string) (string, bool) {
	i, ok := pgSkip(s, 0, false)
	if !ok || i >= len(s) {
		return "", false
	}
	var name string
	switch c := s[i]; {
	case c == '"':
		name, i, ok = pgQuotedIdent(s, i)
	case (c == 'U' || c == 'u') && strings.HasPrefix(s[i+1:], `&"`):
		name, i, ok = pgUnicodeIdent(s, i+2)
	case isPGIdentStart(c):
		end := i + 1
		for end < len(s) && isPGIdentCont(s[end]) {
			end++
		}
		name, i, ok = asciiLower(s[i:end]), end, true
	default:
		return "", false
	}
	if !ok {
		return "", false
	}
	if i, ok = pgSkip(s, i, false); !ok || i != len(s) {
		return "", false
	}
	return name, true
}

// pgQuotedIdent reads the double-quoted identifier at s[i].
func pgQuotedIdent(s string, i int) (string, int, bool) {
	var b strings.Builder
	for i++; i < len(s); i++ {
		if s[i] == '"' {
			if i+1 < len(s) && s[i+1] == '"' {
				b.WriteByte('"')
				i++
				continue
			}
			if b.Len() == 0 {
				return "", 0, false
			}
			return b.String(), i + 1, true
		}
		b.WriteByte(s[i])
	}
	return "", 0, false
}

// pgUnicodeIdent reads the U&"..." identifier whose quote is at s[i], with
// an optional UESCAPE clause.
func pgUnicodeIdent(s string, i int) (string, int, bool) {
	body, end, ok := pgQuotedIdent(s, i)
	if !ok {
		return "", 0, false
	}
	escape := byte('\\')
	if j, ok := pgSkip(s, end, false); ok && len(s)-j >= 7 && strings.EqualFold(s[j:j+7], "uescape") &&
		(j+7 == len(s) || !isPGIdentCont(s[j+7])) {
		k, ok := pgSkip(s, j+7, false)
		if !ok || k+3 > len(s) || s[k] != '\'' || s[k+2] != '\'' {
			return "", 0, false
		}
		escape = s[k+1]
		if isHex(escape) || escape == '+' || escape == '\'' || escape == '"' || isPGSpace(escape) {
			return "", 0, false
		}
		end = k + 3
	}
	var b strings.Builder
	for j := 0; j < len(body); j++ {
		if body[j] != escape {
			b.WriteByte(body[j])
			continue
		}
		n := 4
		if j+1 < len(body) && body[j+1] == escape {
			b.WriteByte(escape)
			j++
			continue
		}
		if j+1 < len(body) && body[j+1] == '+' {
			n = 6
			j++
		}
		if j+n >= len(body) {
			return "", 0, false
		}
		r := rune(0)
		for _, c := range []byte(body[j+1 : j+1+n]) {
			if !isHex(c) {
				return "", 0, false
			}
			r = r<<4 | rune(unhex(c))
		}
		if r == 0 || !utf8.ValidRune(r) {
			return "", 0, false
		}
		b.WriteRune(r)
		j += n
	}
	return b.String(), end, true
}

func isMySQLSpace(c byte) bool {
	return c == ' ' || '\t' <= c && c <= '\r'
}

func isMySQLControl(c byte) bool {
	return c < 0x20 || c == 0x7f
}

// mysqlString reads the single-quoted literal at s[0].
func mysqlString(s string) (string, int, bool) {
	var b strings.Builder
	for i := 1; i < len(s); {
		switch s[i] {
		case '\\':
			if i+1 >= len(s) {
				return "", 0, false
			}
			if e, ok := mysqlEscapes[s[i+1]]; ok {
				b.WriteString(e)
			} else {
				b.WriteByte(s[i+1])
			}
			i += 2
		case '\'':
			if i+1 < len(s) && s[i+1] == '\'' {
				b.WriteByte('\'')
				i += 2
				continue
			}
			return b.String(), i + 1, true
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return "", 0, false
}

// mysqlSkip skips whitespace, comments and at most one semicolon from i.
// Executable comments count only when they hold nothing but whitespace.
// MariaDB also executes /*M! comments.
func mysqlSkip(s string, i int, mariadb bool) (int, bool) {
	semicolon := false
	for i < len(s) {
		switch {
		case isMySQLSpace(s[i]):
			i++
		case s[i] == ';' && !semicolon:
			semicolon = true
			i++
		case s[i] == '#',
			strings.HasPrefix(s[i:], "--") && (i+2 == len(s) || isMySQLSpace(s[i+2]) || isMySQLControl(s[i+2])):
			i = lineEnd(s, i, "\n")
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return i, false
			}
			body := s[i+2 : i+2+end]
			if strings.HasPrefix(body, "!") || mariadb && strings.HasPrefix(body, "M!") {
				body = strings.TrimLeft(body[strings.IndexByte(body, '!')+1:], "0123456789")
				if strings.TrimLeft(body, " \t\n\v\f\r") != "" {
					return i, false
				}
			}
			i += 2 + end + 2
		default:
			return i, true
		}
	}
	return i, true
}

// decodeMySQLLiteral reads value as it was read between the quotes of '%s'
// at the end of a statement.
func decodeMySQLLiteral(value string, mariadb bool) (string, bool) {
	s := "'" + value + "'"
	decoded, end, ok := mysqlString(s)
	if !ok {
		return "", false
	}
	if end, ok = mysqlSkip(s, end, mariadb); !ok || end != len(s) {
		return "", false
	}
	return decoded, true
}

// backticksPaired reports whether every backtick in s is doubled, so that
// s was read between backticks as one identifier.
func backticksPaired(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			if i+1 >= len(s) || s[i+1] != '`' {
				return false
			}
			i++
		}
	}
	return true
}
