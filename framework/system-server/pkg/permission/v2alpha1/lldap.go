package v2alpha1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"
)

var (
	errVerifyBusy        = errors.New("token verification rate limited")
	errVerifyUnavailable = errors.New("token verification unavailable")
	errInvalidToken      = errors.New("invalid access token")
)

type verifiedClaims struct {
	Username string   `json:"username"`
	Groups   []string `json:"groups"`
	Expiry   int64    `json:"exp"`
	SID      string   `json:"sid"`
}

type tokenAuthenticator struct {
	ctx      context.Context
	client   *resty.Client
	limit    *rate.Limiter
	inflight singleflight.Group
}

func newTokenAuthenticator(ctx context.Context, baseURL string) *tokenAuthenticator {
	return &tokenAuthenticator{
		ctx: ctx,
		client: resty.New().SetBaseURL(baseURL).
			SetRedirectPolicy(resty.NoRedirectPolicy()).SetResponseBodyLimit(64 << 10),
		// Smooth bursts locally. Authelia enforces the shared budget across callers.
		limit: rate.NewLimiter(5, 5),
	}
}

func (a *tokenAuthenticator) verify(ctx context.Context, token string) (*verifiedClaims, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Only coalesce in-flight requests. A completed result cannot outlive revocation.
	key := sha256.Sum256([]byte(token))
	done := a.inflight.DoChan(string(key[:]), func() (any, error) {
		// A cancelled first caller must not cancel verification for the other waiters.
		shared, cancel := context.WithTimeout(a.ctx, 4*time.Second)
		defer cancel()
		return a.verifyToken(shared, token)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-done:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.(*verifiedClaims), nil
	}
}

func (a *tokenAuthenticator) verifyToken(ctx context.Context, token string) (*verifiedClaims, error) {
	for attempt := 0; ; attempt++ {
		if err := a.limit.Wait(ctx); err != nil {
			return nil, errVerifyBusy
		}
		resp, err := a.client.R().SetContext(ctx).
			SetHeader("Content-Type", "application/json").
			SetBody(map[string]string{"access_token": token}).
			Post("/auth/token/verify")
		if err != nil {
			return nil, errVerifyUnavailable
		}
		switch resp.StatusCode() {
		case http.StatusOK:
			// Use the verified response, never locally decoded, unverified JWT data.
			var claims verifiedClaims
			if json.Unmarshal(resp.Body(), &claims) != nil || strings.TrimSpace(claims.Username) == "" ||
				strings.TrimSpace(claims.SID) == "" || claims.SID == "none" || claims.Expiry == 0 {
				return nil, errVerifyUnavailable
			}
			if claims.Expiry <= time.Now().Unix() {
				return nil, errInvalidToken
			}
			return &claims, nil
		case http.StatusTooManyRequests:
			// Only retry the read-only verification once, never the business request.
			if attempt != 0 || resp.Header().Get("Retry-After") != "1" {
				return nil, errVerifyBusy
			}
			select {
			case <-ctx.Done():
				return nil, errVerifyBusy
			case <-time.After(time.Second):
			}
		case http.StatusBadRequest, http.StatusUnauthorized:
			return nil, errInvalidToken
		default:
			return nil, errVerifyUnavailable
		}
	}
}
