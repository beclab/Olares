package main

import "testing"

func TestEntryActivation(t *testing.T) {
	for _, c := range []struct {
		value                     string
		present, enabled, invalid bool
	}{
		{"", false, false, false},
		{"", true, false, true},
		{"true", true, true, false},
		{"false", true, false, true},
		{"TRUE", true, false, true},
	} {
		enabled, err := entryEnabled(c.value, c.present)
		if enabled != c.enabled || (err != nil) != c.invalid {
			t.Fatalf("incorrect Entry activation for %+v", c)
		}
	}
}
