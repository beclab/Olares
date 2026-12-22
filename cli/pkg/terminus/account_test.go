package terminus

import (
	"bufio"
	"strings"
	"testing"
)

func TestReadInstallationUsername(t *testing.T) {
	for _, tc := range []struct {
		input       string
		want        string
		interactive bool
	}{
		{input: "alice42", want: "alice42"},
		{input: "alice42@Example.Test", want: "alice42"},
		{input: "", want: "fresh42", interactive: true},
		{input: "@example.test", want: "fresh42", interactive: true},
		{input: "  @example.test", want: "fresh42", interactive: true},
		{input: "alice42@", want: "alice42"},
		{input: "alice42@example.test@extra.test", want: "alice42"},
		{input: "alice42@-bad.example", want: "alice42"},
		{input: " alice42 @example.test\n", want: "alice42"},
		{input: "Alice42@example.test"},
		{input: "alice-bob"},
		{input: "protected@example.test"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			openedInput := false
			got, err := readInstallationUsername(tc.input, func() (*bufio.Reader, error) {
				openedInput = true
				return bufio.NewReader(strings.NewReader("protected@example.test\nfresh42@example.test\n")), nil
			})
			if openedInput != tc.interactive {
				t.Errorf("opened interactive input = %t, want %t", openedInput, tc.interactive)
			}
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Errorf("readInstallationUsername(%q) = (%q, %v), want username %q", tc.input, got, err, tc.want)
			}
		})
	}
}
