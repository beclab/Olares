package userspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUserChartRootPinsPublishedBundle(t *testing.T) {
	root := t.TempDir()
	assertRoot := func(want string) {
		t.Helper()
		if got, err := userChartRoot(root); got != want || err != nil {
			t.Fatalf("user chart root = %q, %v; want %q", got, err, want)
		}
	}
	assertRoot(root)
	for _, name := range []string{".bundle.aaaaaaaa", ".bundle.bbbbbbbb"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, name), 0700))
	}
	publish := func(target string) {
		t.Helper()
		stage := filepath.Join(root, ".next")
		require.NoError(t, os.Symlink(target, stage))
		require.NoError(t, os.Rename(stage, filepath.Join(root, "current")))
	}
	publish(".bundle.aaaaaaaa")
	oldRoot, err := userChartRoot(root)
	if err != nil || oldRoot != filepath.Join(root, ".bundle.aaaaaaaa") {
		t.Fatalf("unexpected initial bundle %q, %v", oldRoot, err)
	}
	publish(".bundle.bbbbbbbb")
	assertRoot(filepath.Join(root, ".bundle.bbbbbbbb"))
	if _, err := os.Stat(oldRoot); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../.bundle.aaaaaaaa", ".bundle.cccccccc"} {
		publish(bad)
		if _, err := userChartRoot(root); err == nil {
			t.Fatalf("accepted invalid or missing snapshot %q", bad)
		}
	}
}
