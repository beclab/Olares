package utils

import "testing"

func TestMatchOlaresVersion(t *testing.T) {
	cases := []struct {
		version, versionRange string
		want                  bool
	}{
		// Unknown cluster version passes, as MatchVersion always allowed.
		{"", ">=1.12.9", true},
		// Ranges with a -0 suffix: same answers as the old check.
		{"1.12.9", ">=1.12.7-0", true},
		{"1.12.9-20261201", ">=1.12.7-0", true},
		{"1.12.6", ">=1.12.7-0", false},
		// Ranges without the suffix now admit daily and rc builds.
		{"1.12.9-20261201", ">=1.12.9", true},
		{"1.12.9-rc.1", ">=1.12.9", true},
		{"1.12.8-20261201", ">=1.12.9", false},
		{"1.13.0-20261201", "<1.13.0", false},
		// Invalid input is refused.
		{"undefined", ">=1.12.9", false},
		{"1.12.9", "not a range", false},
	}
	for _, c := range cases {
		if got := MatchOlaresVersion(c.version, c.versionRange); got != c.want {
			t.Errorf("MatchOlaresVersion(%q, %q) = %v, want %v", c.version, c.versionRange, got, c.want)
		}
	}
}
