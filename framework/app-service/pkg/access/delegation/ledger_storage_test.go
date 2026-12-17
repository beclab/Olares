//go:build accessenvtest

package delegation

import (
	"crypto/ed25519"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

func TestLedgerStorage(t *testing.T) {
	dir := t.TempDir()
	server := exec.CommandContext(t.Context(), os.Getenv("TEST_NATS_SERVER"), "-js", "-a", "127.0.0.1", "-p", "-1", "-sd", dir, "--ports_file_dir", dir)
	require.NoError(t, server.Start())
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	var ports struct {
		NATS []string `json:"nats"`
	}
	require.Eventually(t, func() bool {
		names, _ := filepath.Glob(filepath.Join(dir, "*.ports"))
		if len(names) != 1 {
			return false
		}
		data, err := os.ReadFile(names[0])
		return err == nil && json.Unmarshal(data, &ports) == nil && len(ports.NATS) > 0
	}, 8*time.Second, 25*time.Millisecond)
	address, err := url.Parse(ports.NATS[0])
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", address.Hostname())
	connect := func() jetstream.JetStream {
		nc, err := nats.Connect(address.String(), nats.NoReconnect())
		require.NoError(t, err)
		t.Cleanup(nc.Close)
		js, err := jetstream.New(nc)
		require.NoError(t, err)
		return js
	}
	ctx := t.Context()
	kv, err := connect().CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "delegation", Storage: jetstream.FileStorage})
	require.NoError(t, err)
	pub, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	l := Ledger{kv, "issuer", "receiver"}
	s := Scope{Tenant: "alice", Caller: "caller", Action: "read", Resource: "a", GrantUID: "one", InstanceUID: "installed"}
	now := time.Now()
	issue := func() (string, error) { return l.Issue(ctx, key, "alice", s, now, now.Add(time.Minute)) }
	receiver := func() Receiver {
		other, err := connect().KeyValue(ctx, "delegation")
		require.NoError(t, err)
		copy := l
		copy.KV = other
		return Receiver{pub, l.Issuer, l.Audience, copy.Consume}
	}
	raw, err := issue()
	require.NoError(t, err)
	a, b := receiver(), receiver()
	other, err := Sign(key, l.Issuer, l.Audience, "alice", s, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.ErrorIs(t, a.Verify(ctx, other, "alice", s, now), ErrDenied)
	var wg sync.WaitGroup
	var successes atomic.Int32
	for _, r := range []Receiver{a, b, a, b} {
		wg.Go(func() {
			if r.Verify(ctx, raw, "alice", s, now) == nil {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	require.Equal(t, int32(1), successes.Load())
	require.ErrorIs(t, receiver().Verify(ctx, raw, "alice", s, now), ErrDenied)
	_, err = issue()
	require.ErrorIs(t, err, ErrDenied)
	s.GrantUID = "two"
	raw, err = issue()
	require.NoError(t, err)
	require.NoError(t, l.Revoke(ctx, s.GrantUID))
	require.ErrorIs(t, b.Verify(ctx, raw, "alice", s, now), ErrDenied)
}
