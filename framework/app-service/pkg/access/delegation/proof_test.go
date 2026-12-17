package delegation

import (
	"context"
	"crypto/ed25519"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBoundDelegation(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	scope := Scope{Tenant: "alice", Caller: "desktop-sa", Action: "GET", Resource: "/app-service/v1/systemenvs", GrantUID: "grant", InstanceUID: "installed"}
	now := time.Unix(1800000000, 0)
	sign := func() string {
		token, err := Sign(key, "auth", "app-service", "alice", scope, now, now.Add(time.Minute))
		require.NoError(t, err)
		return token
	}
	token := sign()
	_, err = Sign(key, "auth", "app-service", "alice", scope, now, now.Add(61*time.Second))
	require.ErrorIs(t, err, ErrDenied)
	var seen sync.Map
	var revoked atomic.Bool
	r := Receiver{Key: pub, Issuer: "auth", Audience: "app-service", Consume: func(ctx context.Context, user string, s Scope, id string, expiry time.Time) error {
		if revoked.Load() {
			return errors.New("revoked")
		}
		if _, loaded := seen.LoadOrStore(id, true); loaded {
			return errors.New("replayed")
		}
		return nil
	}}
	deny := func(candidate Receiver, raw, user string, s Scope, at time.Time) {
		t.Helper()
		require.ErrorIs(t, candidate.Verify(t.Context(), raw, user, s, at), ErrDenied)
	}
	for _, change := range []func(*Scope){
		func(s *Scope) { s.Action = "PUT" }, func(s *Scope) { s.Caller = "other" }, func(s *Scope) { s.Tenant = "bob" },
		func(s *Scope) { s.InstanceUID = "reinstalled" }, func(s *Scope) { s.Resource += "/other" }, func(s *Scope) { s.GrantUID = "reissued" },
	} {
		s := scope
		change(&s)
		deny(r, token, "alice", s, now)
	}
	wrong := r
	wrong.Audience = "wrong"
	deny(wrong, token, "alice", scope, now)
	wrong = r
	wrong.Issuer = "other"
	deny(wrong, token, "alice", scope, now)
	wrong = r
	wrong.Consume = nil
	deny(wrong, token, "alice", scope, now)
	deny(r, token, "bob", scope, now)
	deny(r, token+"x", "alice", scope, now)
	deny(r, token, "alice", scope, now.Add(time.Minute))
	deny(r, token, "alice", scope, now.Add(-time.Second))
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if r.Verify(t.Context(), token, "alice", scope, now) == nil {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	require.Equal(t, int32(1), successes.Load())
	revoked.Store(true)
	deny(r, sign(), "alice", scope, now)
}
