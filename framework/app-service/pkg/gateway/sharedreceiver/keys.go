package sharedreceiver

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/go-jose/go-jose/v4"
	"sigs.k8s.io/json"
)

const (
	authKeysURL = "http://authelia-backend.os-framework:9091/api/user-assertion/keys"
	maxJWKS     = 8192
)

var errKeys = errors.New("invalid Shared assertion keys")

// ParseAuthKeys accepts the public projection of Auth's Ed25519 key ring.
// The caller must establish provenance independently of these self-identifiers.
func ParseAuthKeys(raw string) (map[string]ed25519.PublicKey, error) {
	var doc struct {
		Keys []struct {
			Type      string `json:"kty"`
			Curve     string `json:"crv"`
			ID        string `json:"kid"`
			Algorithm string `json:"alg"`
			Use       string `json:"use"`
			X         string `json:"x"`
		} `json:"keys"`
	}
	if len(raw) == 0 || len(raw) > maxJWKS {
		return nil, errKeys
	}
	if issues, err := json.UnmarshalStrict([]byte(raw), &doc); err != nil || len(issues) != 0 || len(doc.Keys) == 0 || len(doc.Keys) > 3 {
		return nil, errKeys
	}
	keys := make(map[string]ed25519.PublicKey, len(doc.Keys))
	for _, k := range doc.Keys {
		if k.Type != "OKP" || k.Curve != "Ed25519" || k.Algorithm != "EdDSA" || k.Use != "sig" || keys[k.ID] != nil {
			return nil, errKeys
		}
		pub, err := base64.RawURLEncoding.Strict().DecodeString(k.X)
		if err != nil || len(pub) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(pub) != k.X {
			return nil, errKeys
		}
		jwk := jose.JSONWebKey{Key: ed25519.PublicKey(pub)}
		sum, err := jwk.Thumbprint(crypto.SHA256)
		if err != nil || base64.RawURLEncoding.EncodeToString(sum) != k.ID {
			return nil, errKeys
		}
		keys[k.ID] = ed25519.PublicKey(pub)
	}
	return keys, nil
}

// FetchAuthKeys is for the meshed publisher only. Never call it from a
// request handler or from each replica. Linkerd must enforce the Auth peer.
func FetchAuthKeys(ctx context.Context) (string, error) {
	return fetchKeys(ctx, keyTransport)
}

var keyTransport = &http.Transport{DisableCompression: true, IdleConnTimeout: 90 * time.Second, MaxConnsPerHost: 2}

func fetchKeys(ctx context.Context, tr http.RoundTripper) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, authKeysURL, nil)
	if err != nil {
		return "", err
	}
	// RoundTrip never follows redirects or inherits proxy settings.
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || resp.StatusCode != http.StatusOK || resp.ContentLength > maxJWKS {
		return "", errKeys
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxJWKS+1))
	if err != nil {
		return "", err
	}
	raw := string(data)
	if _, err = ParseAuthKeys(raw); err != nil {
		return "", err
	}
	return raw, nil
}
