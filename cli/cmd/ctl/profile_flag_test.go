package ctl

import (
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/pkg/cliconfig"
	"github.com/beclab/Olares/cli/pkg/credential"
)

func TestProfileFlagReachesEveryVerb(t *testing.T) {
	root := NewDefaultCommand()
	for _, path := range [][]string{
		{"market", "list"},
		{"cluster", "pod", "list"},
		{"profile", "whoami"},
	} {
		cmd, _, err := root.Find(path)
		if err != nil {
			t.Fatalf("find %v: %v", path, err)
		}
		if cmd.Flag("profile") == nil {
			t.Errorf("%s has no --profile", cmd.CommandPath())
		}
	}
}

func TestProfileVerbsRefuseTheProfileFlag(t *testing.T) {
	discardProcessOutput(t)
	t.Setenv("OLARES_CLI_HOME", t.TempDir())
	t.Setenv(credential.EnvCredentialsDir, t.TempDir())
	if err := cliconfig.SaveMultiProfileConfig(&cliconfig.MultiProfileConfig{
		CurrentProfile: "a",
		Profiles: []cliconfig.ProfileConfig{
			{Name: "a", OlaresID: "alice@olares.com"},
			{Name: "b", OlaresID: "bob@olares.com"},
		},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	for _, args := range [][]string{
		{"profile", "use", "b", "--profile", "b"},
		{"profile", "remove", "b", "--profile", "b"},
		{"profile", "list", "--profile", "b"},
	} {
		root := NewDefaultCommand()
		root.SetArgs(args)
		err := root.Execute()
		if err == nil || !strings.Contains(err.Error(), "does not take the global --profile flag") {
			t.Errorf("%v: err = %v, want the --profile refusal", args, err)
		}
	}

	cfg, err := cliconfig.LoadMultiProfileConfig()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if cfg.CurrentProfile != "a" || len(cfg.Profiles) != 2 {
		t.Errorf("config changed: current=%q profiles=%d", cfg.CurrentProfile, len(cfg.Profiles))
	}
}
