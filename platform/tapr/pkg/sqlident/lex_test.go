package sqlident

import "testing"

// The expectations below are what PostgreSQL 17, MySQL 8.0 and MariaDB 10.6
// made of each value when it was spliced into the old statements.

func TestDecodePostgresLiteral(t *testing.T) {
	cases := map[string]struct {
		want string
		ok   bool
	}{
		"plain":                    {"plain", true},
		"a''b":                     {"a'b", true},
		`a\b`:                      {`a\b`, true},
		"a'\n'b":                   {"ab", true},
		"a'\r\r'b":                 {"ab", true},
		"a'\v\n'b":                 {"ab", true},
		"a'\f\n\v'b":               {"ab", true},
		"a' --c\n'b":               {"ab", true},
		"a'\n-- c\n -- d\n'b":      {"ab", true},
		"a'\n'b'\n'c":              {"abc", true},
		"x'\n'":                    {"x", true},
		"x'\n'''":                  {"x'", true},
		"x' --":                    {"x", true},
		"x'\n--c":                  {"x", true},
		"a'\n-- c'b":               {"a", true},
		"x'; ; --":                 {"x", true},
		"x' /* a /* b */ c */ --":  {"x", true},
		"x'\f--":                   {"x", true},
		"a'b":                      {"", false},
		"a' 'b":                    {"", false},
		"a'\v'b":                   {"", false},
		"a' /*c*/\n'b":             {"", false},
		"x';":                      {"", false},
		"x' /* c */":               {"", false},
		"x'--\r":                   {"", false},
		"x'\u00a0--":               {"", false},
		"x' /* a /* b */":          {"", false},
		"x' valid until 'infinity": {"", false},
	}
	for in, c := range cases {
		got, ok := decodePostgresLiteral(in)
		if ok != c.ok || got != c.want {
			t.Errorf("decodePostgresLiteral(%q) = %q, %v; want %q, %v", in, got, ok, c.want, c.ok)
		}
	}
}

func TestDecodePostgresIdent(t *testing.T) {
	cases := map[string]struct {
		want string
		ok   bool
	}{
		"HYS_Abc":                   {"hys_abc", true},
		"hys_$":                     {"hys_$", true},
		"hys_ÄÖ":                    {"hys_ÄÖ", true},
		" hys_sp ":                  {"hys_sp", true},
		"\vhys_vv\f":                {"hys_vv", true},
		`"Hys_Mixed"`:               {"Hys_Mixed", true},
		`"hys_q""x"`:                {`hys_q"x`, true},
		"\"hys_E\"\t":               {"hys_E", true},
		"hys_c/*c*/":                {"hys_c", true},
		"--c\nhys_dd":               {"hys_dd", true},
		`U&"hys_u"`:                 {"hys_u", true},
		`U&"hys_\0075"`:             {"hys_u", true},
		`u&"hys_\+000076"`:          {"hys_v", true},
		`U&"hys_\\w"`:               {`hys_\w`, true},
		`U&"hys_!0078" UESCAPE '!'`: {"hys_x", true},
		"ns_app-db":                 {"", false},
		"1hys":                      {"", false},
		`""`:                        {"", false},
		`"hys_a" "b"`:               {"", false},
		"hys_a, hys_b":              {"", false},
		`U&"hys_\zz"`:               {"", false},
		"hys_a.b":                   {"", false},
	}
	for in, c := range cases {
		got, ok := decodePostgresIdent(in)
		if ok != c.ok || got != c.want {
			t.Errorf("decodePostgresIdent(%q) = %q, %v; want %q, %v", in, got, ok, c.want, c.ok)
		}
	}
}

func TestDecodeMySQLLiteral(t *testing.T) {
	cases := []struct {
		in      string
		mariadb bool
		want    string
		ok      bool
	}{
		{"plain", false, "plain", true},
		{`a\'b`, false, "a'b", true},
		{"a''b", false, "a'b", true},
		{`a\nb\Z\%\_\q`, false, "a\nb\x1a\\%\\_q", true},
		{`a\é`, false, "aé", true},
		{"x'-- ", false, "x", true},
		{"x'--\x7f", false, "x", true},
		{"x'--\r", false, "x", true},
		{"x' #c", false, "x", true},
		{"x'\v#", false, "x", true},
		{"x' -- c\n-- d\n#", false, "x", true},
		{"x' ;-- ", false, "x", true},
		{"x' /* -- */ #", false, "x", true},
		{"x' /*!*/ -- ", false, "x", true},
		{"x' /*!50000 */ -- ", false, "x", true},
		{"x' /*+ c */ -- ", false, "x", true},
		{"x' /*M! c */ -- ", false, "x", true},
		{"x' /*M! c */ -- ", true, "", false},
		{"x' /*! c */ -- ", false, "", false},
		{"x'--", false, "", false},
		{"x'--x", false, "", false},
		{"x'#c\n", false, "", false},
		{"x'; ; -- ", false, "", false},
		{"x' 'y", false, "", false},
		{"x'\n'y", false, "", false},
		{"x'\u00a0-- ", false, "", false},
		{"x' /* a /* b */ */", false, "", false},
		{`a\`, false, "", false},
		{"a'b", false, "", false},
	}
	for _, c := range cases {
		got, ok := decodeMySQLLiteral(c.in, c.mariadb)
		if ok != c.ok || got != c.want {
			t.Errorf("decodeMySQLLiteral(%q, %v) = %q, %v; want %q, %v", c.in, c.mariadb, got, ok, c.want, c.ok)
		}
	}
}

func TestQuoteMySQLIdentForDropKeepsPairedBackticks(t *testing.T) {
	cases := map[string]string{
		"hys_a``b":  "`hys_a``b`",
		"``hys":     "```hys`",
		"hys_a```b": "`hys_a``````b`",
		"hys_a`b":   "`hys_a``b`",
	}
	for in, want := range cases {
		if got, err := QuoteMySQLIdentForDrop(in); err != nil || got != want {
			t.Errorf("QuoteMySQLIdentForDrop(%q) = %s, %v; want %s", in, got, err, want)
		}
	}
}
