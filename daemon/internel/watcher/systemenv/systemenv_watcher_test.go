package systemenv

import (
	"context"
	"testing"

	"github.com/beclab/Olares/daemon/pkg/commands"
	"k8s.io/apimachinery/pkg/watch"
)

func TestDIDServiceOverride(t *testing.T) {
	origDID, origRemote := commands.OLARES_DID_SERVICE, commands.OLARES_REMOTE_SERVICE
	t.Cleanup(func() {
		commands.OLARES_DID_SERVICE, commands.OLARES_REMOTE_SERVICE = origDID, origRemote
	})
	commands.OLARES_REMOTE_SERVICE = "https://remote.example"
	commands.OLARES_DID_SERVICE = ""
	ctx := context.Background()

	steps := []struct {
		name  string
		event watch.EventType
		obj   map[string]any
		want  string
	}{
		{"set", watch.Added, map[string]any{"envName": didServiceEnv, "value": "http://10.0.0.1:39081"}, "http://10.0.0.1:39081/did/1.0/name/"},
		{"bookmark ignored", watch.Bookmark, map[string]any{"envName": didServiceEnv}, "http://10.0.0.1:39081/did/1.0/name/"},
		{"cleared", watch.Modified, map[string]any{"envName": didServiceEnv, "value": ""}, "https://remote.example/did/1.0/name/"},
		{"default used", watch.Modified, map[string]any{"envName": didServiceEnv, "default": "http://10.0.0.2"}, "http://10.0.0.2/did/1.0/name/"},
		{"deleted", watch.Deleted, map[string]any{"envName": didServiceEnv, "value": "http://10.0.0.2"}, "https://remote.example/did/1.0/name/"},
	}
	for _, s := range steps {
		handleSystemEnvEvent(ctx, s.event, s.obj)
		got, err := commands.DIDGateURL()
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if got != s.want {
			t.Fatalf("%s: DIDGateURL() = %q, want %q", s.name, got, s.want)
		}
	}
}

func TestRemoteServiceIgnoresEmpty(t *testing.T) {
	orig := commands.OLARES_REMOTE_SERVICE
	t.Cleanup(func() { commands.OLARES_REMOTE_SERVICE = orig })
	commands.OLARES_REMOTE_SERVICE = "https://remote.example"

	handleSystemEnvEvent(context.Background(), watch.Modified, map[string]any{"envName": "OLARES_SYSTEM_REMOTE_SERVICE", "value": ""})
	handleSystemEnvEvent(context.Background(), watch.Deleted, map[string]any{"envName": "OLARES_SYSTEM_REMOTE_SERVICE"})
	if commands.OLARES_REMOTE_SERVICE != "https://remote.example" {
		t.Fatalf("OLARES_REMOTE_SERVICE = %q", commands.OLARES_REMOTE_SERVICE)
	}
}
