// Package delegation verifies single-use, operation-bound user proofs.
// Signing keys are dedicated to this protocol, never gateway caller keys.
package delegation

import (
	"context"
	"crypto/ed25519"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const maxLifetime = time.Minute

var ErrDenied = errors.New("invalid or inactive delegation")

// Scope must be reconstructed independently by the receiver using the
// authenticated peer, resource owner and current authorization record.
type Scope struct {
	Tenant      string `json:"tenant"`
	Caller      string `json:"caller"`
	Action      string `json:"action"`
	Resource    string `json:"resource"`
	GrantUID    string `json:"grantUID"`
	InstanceUID string `json:"instanceUID"`
}

func (s Scope) valid() bool {
	return s.Tenant != "" && s.Caller != "" && s.Action != "" && s.Resource != "" && s.GrantUID != "" && s.InstanceUID != ""
}

type claims struct {
	jwt.RegisteredClaims
	Scope Scope `json:"scope"`
}

// Sign is called only after the issuer verifies the session or task and
// current grant. deadline must not outlive either credential.
func Sign(key ed25519.PrivateKey, issuer, audience, user string, scope Scope, now, deadline time.Time) (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	return sign(key, issuer, audience, user, scope, now, deadline, id.String())
}

func sign(key ed25519.PrivateKey, issuer, audience, user string, scope Scope, now, deadline time.Time, id string) (string, error) {
	if len(key) != ed25519.PrivateKeySize || !scope.valid() || issuer == "" || audience == "" || user == "" || now.IsZero() || deadline.Unix() <= now.Unix() || deadline.Sub(now) > maxLifetime {
		return "", ErrDenied
	}
	c := claims{RegisteredClaims: jwt.RegisteredClaims{
		Issuer: issuer, Audience: jwt.ClaimStrings{audience}, Subject: user, ID: id,
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(deadline),
	}, Scope: scope}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c)
	token.Header["typ"] = "olares-delegation+jwt"
	return token.SignedString(key)
}

// Consume must transactionally check revocation and reserve the proof ID
// until expiry across all replicas. An unavailable store denies the call.
type Consume func(ctx context.Context, user string, scope Scope, id string, expiry time.Time) error

type Receiver struct {
	Key              ed25519.PublicKey
	Issuer, Audience string
	Consume          Consume
}

func (r Receiver) Verify(ctx context.Context, raw, user string, expected Scope, now time.Time) error {
	if ctx.Err() != nil || len(r.Key) != ed25519.PublicKeySize || r.Issuer == "" || r.Audience == "" || r.Consume == nil || user == "" || !expected.valid() || now.IsZero() || len(raw) > 8192 {
		return ErrDenied
	}
	var c claims
	token, err := jwt.ParseWithClaims(raw, &c, func(t *jwt.Token) (any, error) { return r.Key, nil },
		jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithIssuer(r.Issuer), jwt.WithAudience(r.Audience), jwt.WithSubject(user),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithTimeFunc(func() time.Time { return now }), jwt.WithStrictDecoding())
	if err != nil || !token.Valid || token.Header["typ"] != "olares-delegation+jwt" || len(c.Audience) != 1 || c.ID == "" || c.IssuedAt == nil || c.ExpiresAt == nil || c.ExpiresAt.Sub(c.IssuedAt.Time) > maxLifetime || c.Scope != expected {
		return ErrDenied
	}
	if err := r.Consume(ctx, user, expected, c.ID, c.ExpiresAt.Time); err != nil {
		return ErrDenied
	}
	return nil
}
