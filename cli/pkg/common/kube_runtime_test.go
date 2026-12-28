package common

import (
	"strings"
	"testing"
)

func TestArgumentForLogLeavesSecretsOut(t *testing.T) {
	arg := Argument{
		MasterHostConfig: &MasterHostConfig{MasterHost: "10.0.0.1", MasterSSHPassword: "secret-1"},
		User:             &User{UserName: "alice", Password: "secret-2"},
		Storage: &Storage{
			StorageBucket: "bucket", StorageAccessKey: "secret-3", StorageSecretKey: "secret-4",
			StorageToken: "secret-5", StorageSyncSecret: "secret-6",
		},
	}
	got := arg.forLog()
	if strings.Contains(got, "secret-") {
		t.Errorf("in the log: %s", got)
	}
	for _, kept := range []string{"10.0.0.1", "alice", "bucket"} {
		if !strings.Contains(got, kept) {
			t.Errorf("without %q: %s", kept, got)
		}
	}
	if arg.MasterSSHPassword != "secret-1" || arg.User.Password != "secret-2" || arg.Storage.StorageSecretKey != "secret-4" {
		t.Error("the argument itself changed")
	}
	_ = Argument{}.forLog()
}
