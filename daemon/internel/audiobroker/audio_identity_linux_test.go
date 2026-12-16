//go:build linux

package audiobroker

import "testing"

func TestPreferredAudioUID(t *testing.T) {
	tests := []struct {
		name       string
		candidates []uint32
		want       string
	}{
		{name: "none", want: ""},
		{name: "ignore root", candidates: []uint32{0}, want: ""},
		{name: "prefer 1000", candidates: []uint32{1001, 1000, 1002}, want: "1000"},
		{name: "prefer 1000 across duplicates", candidates: []uint32{1001, 1001, 1000}, want: "1000"},
		{name: "lowest non-root fallback", candidates: []uint32{1003, 1001, 1002}, want: "1001"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := preferredAudioUID(test.candidates); got != test.want {
				t.Fatalf("preferredAudioUID(%v) = %q, want %q", test.candidates, got, test.want)
			}
		})
	}
}
