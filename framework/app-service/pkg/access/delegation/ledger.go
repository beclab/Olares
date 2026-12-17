package delegation

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"
)

// Ledger uses a dedicated, durable KV bucket. Each grant UID authorizes one
// attempt. A retry after denial or ambiguous commit needs a new authorization
// and UID. Retain tombstones beyond the entire authorization lifetime.
type Ledger struct {
	KV               jetstream.KeyValue
	Issuer, Audience string
}

func grantKey(uid string) string {
	sum := sha256.Sum256([]byte(uid))
	return hex.EncodeToString(sum[:])
}

func (l Ledger) digest(user string, s Scope, id string, expiry time.Time) []byte {
	data, _ := json.Marshal([]any{l.Issuer, l.Audience, user, s, id, expiry.Unix()})
	sum := sha256.Sum256(data)
	return sum[:]
}

// Issue is the sole creator. Do not write bearer tokens or raw claims to KV.
func (l Ledger) Issue(ctx context.Context, key ed25519.PrivateKey, user string, s Scope, now, deadline time.Time) (string, error) {
	if l.KV == nil || ctx.Err() != nil {
		return "", ErrDenied
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	raw, err := sign(key, l.Issuer, l.Audience, user, s, now, deadline, id.String())
	if err != nil {
		return "", err
	}
	_, err = l.KV.Create(ctx, grantKey(s.GrantUID), l.digest(user, s, id.String(), deadline))
	if err != nil {
		return "", ErrDenied
	}
	return raw, nil
}

// Revoke and Consume serialize on the same key. Revoking before Issue also
// blocks later creation. Never resurrect a spent key with a second Create.
func (l Ledger) Revoke(ctx context.Context, uid string) error {
	if l.KV == nil || uid == "" {
		return ErrDenied
	}
	_, err := l.KV.Put(ctx, grantKey(uid), []byte("revoked"))
	return err
}

func (l Ledger) Consume(ctx context.Context, user string, s Scope, id string, expiry time.Time) error {
	if l.KV == nil || id == "" || !s.valid() {
		return ErrDenied
	}
	k := grantKey(s.GrantUID)
	entry, err := l.KV.Get(ctx, k)
	if err != nil || entry == nil || entry.Revision() == 0 || !bytes.Equal(entry.Value(), l.digest(user, s, id, expiry)) {
		return ErrDenied
	}
	if _, err := l.KV.Update(ctx, k, []byte("spent"), entry.Revision()); err != nil {
		return ErrDenied
	}
	return nil
}
