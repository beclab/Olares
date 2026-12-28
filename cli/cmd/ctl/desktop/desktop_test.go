package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStart(t *testing.T) {
	const fake = `#!/bin/sh
echo "$*" >> "$CALLS"
if [ "$1" = "$FAIL_ACTION" ]; then
    echo "access denied" >&2
    exit 1
fi
if [ "$1" = show ]; then
    echo "$STATUS"
fi
`
	const loaded = "LoadState=loaded\nActiveState="
	for _, tt := range []struct {
		name, status, failAction string
		wantStart                bool
		wantErr, wantOut         string
	}{
		{"missing", "LoadState=not-found\nActiveState=inactive", "", false, "not found", ""},
		{"query failure", "", "show", false, "access denied", ""},
		{"incomplete", "LoadState=loaded", "", false, "missing ActiveState", ""},
		{"masked", "LoadState=masked", "", false, "masked", ""},
		{"running", "ActiveState=active\nLoadState=loaded", "", false, "", "already running"},
		{"reloading", loaded + "reloading", "", false, "", "already running"},
		{"stopped", loaded + "inactive", "", true, "", "started"},
		{"failed", loaded + "failed", "", true, "", "started"},
		{"start failure", loaded + "inactive", "start", true, "access denied", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(fake), 0700); err != nil {
				t.Fatal(err)
			}
			calls := filepath.Join(dir, "calls")
			t.Setenv("PATH", dir)
			t.Setenv("CALLS", calls)
			t.Setenv("STATUS", tt.status)
			t.Setenv("FAIL_ACTION", tt.failAction)
			cmd := NewDesktopCommand()
			cmd.SetArgs([]string{"start"})
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			var out strings.Builder
			cmd.SetOut(&out)
			err := cmd.Execute()
			if (err != nil) != (tt.wantErr != "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
			if !strings.Contains(out.String(), tt.wantOut) || tt.wantOut == "" && out.Len() != 0 {
				t.Errorf("output = %q, want %q", out.String(), tt.wantOut)
			}
			got, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			want := "show --property=LoadState,ActiveState olares-desktop.service\n"
			if tt.wantStart {
				want += "start olares-desktop.service\n"
			}
			if string(got) != want {
				t.Errorf("systemctl calls = %q, want %q", got, want)
			}
		})
	}
}
