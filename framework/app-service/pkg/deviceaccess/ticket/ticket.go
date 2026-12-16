package ticket

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	TicketType               = "olares-device-access+jwt"
	AudioBrokerAudience      = "olares-audio-broker"
	DefaultTicketTTL         = 120 * time.Second
	DefaultTicketRenewBefore = 30 * time.Second
)

var (
	ErrInvalidTicket = errors.New("invalid device access ticket")
	ErrExpiredTicket = errors.New("expired device access ticket")
)

type ticketHeader struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
	KeyID     string `json:"kid"`
}

// TicketClaims binds one short-lived stream permission to one Pod, node,
// peripheral and audio direction.
type TicketClaims struct {
	Issuer    string `json:"iss"`
	Audience  string `json:"aud"`
	Subject   string `json:"sub"`
	ID        string `json:"jti"`
	IssuedAt  int64  `json:"iat"`
	NotBefore int64  `json:"nbf"`
	ExpiresAt int64  `json:"exp"`

	Node          string `json:"node"`
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	PodUID        string `json:"podUID"`
	Workload      string `json:"workload"`
	AdapterRef    string `json:"adapterRef"`
	Adapter       string `json:"adapter"`
	Address       string `json:"address"`
	Ref           string `json:"ref"`
	Direction     string `json:"direction"`
	GrantRevision string `json:"grantRevision"`
	SessionRef    string `json:"sessionRef"`
	HolderEpoch   int64  `json:"holderEpoch"`
}

// ClaimsInput contains the non-temporal fields used to create TicketClaims.
type ClaimsInput struct {
	Node          string
	Namespace     string
	PodName       string
	PodUID        string
	Workload      string
	AdapterRef    string
	Adapter       string
	Address       string
	Ref           string
	Direction     string
	GrantRevision string
	SessionRef    string
	HolderEpoch   int64
}

// NewTicketClaims creates claims with a cryptographically random ID.
func NewTicketClaims(input ClaimsInput, now time.Time, ttl time.Duration) (TicketClaims, error) {
	if ttl <= 0 {
		return TicketClaims{}, fmt.Errorf("ticket TTL must be positive")
	}
	id, err := randomTicketID()
	if err != nil {
		return TicketClaims{}, err
	}
	now = now.UTC()
	return TicketClaims{
		Issuer:        "olares-device-access-agent/" + input.Node,
		Audience:      AudioBrokerAudience,
		Subject:       "pod:" + input.Namespace + ":" + input.PodUID,
		ID:            id,
		IssuedAt:      now.Unix(),
		NotBefore:     now.Unix(),
		ExpiresAt:     now.Add(ttl).Unix(),
		Node:          input.Node,
		Namespace:     input.Namespace,
		PodName:       input.PodName,
		PodUID:        input.PodUID,
		Workload:      input.Workload,
		AdapterRef:    input.AdapterRef,
		Adapter:       input.Adapter,
		Address:       input.Address,
		Ref:           input.Ref,
		Direction:     input.Direction,
		GrantRevision: input.GrantRevision,
		SessionRef:    input.SessionRef,
		HolderEpoch:   input.HolderEpoch,
	}, nil
}

// SignTicket returns a compact JWS signed with Ed25519.
func SignTicket(privateKey ed25519.PrivateKey, claims TicketClaims) (string, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("invalid Ed25519 private key size: %d", len(privateKey))
	}
	header := ticketHeader{
		Algorithm: "EdDSA",
		Type:      TicketType,
		KeyID:     PublicKeyID(privateKey.Public().(ed25519.PublicKey)),
	}
	headerJSON, err := json.Marshal(header)
	if err != nil {
		return "", fmt.Errorf("marshal ticket header: %w", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal ticket claims: %w", err)
	}
	encodedHeader := base64.RawURLEncoding.EncodeToString(headerJSON)
	encodedClaims := base64.RawURLEncoding.EncodeToString(claimsJSON)
	signingInput := encodedHeader + "." + encodedClaims
	signature := ed25519.Sign(privateKey, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// VerifyOptions constrains a ticket to the broker operation being opened.
type VerifyOptions struct {
	Now       time.Time
	ClockSkew time.Duration
	Audience  string
	Node      string
	Ref       string
	Direction string
}

// VerifyTicket verifies the signature, temporal claims and requested resource.
func VerifyTicket(publicKey ed25519.PublicKey, ticket string, options VerifyOptions) (TicketClaims, error) {
	parts := strings.Split(ticket, ".")
	if len(parts) != 3 {
		return TicketClaims{}, fmt.Errorf("%w: compact JWS must have three parts", ErrInvalidTicket)
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return TicketClaims{}, fmt.Errorf("%w: decode header: %v", ErrInvalidTicket, err)
	}
	var header ticketHeader
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return TicketClaims{}, fmt.Errorf("%w: decode header JSON: %v", ErrInvalidTicket, err)
	}
	if header.Algorithm != "EdDSA" || header.Type != TicketType || header.KeyID != PublicKeyID(publicKey) {
		return TicketClaims{}, fmt.Errorf("%w: unsupported or mismatched header", ErrInvalidTicket)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return TicketClaims{}, fmt.Errorf("%w: decode signature: %v", ErrInvalidTicket, err)
	}
	if !ed25519.Verify(publicKey, []byte(parts[0]+"."+parts[1]), signature) {
		return TicketClaims{}, fmt.Errorf("%w: signature verification failed", ErrInvalidTicket)
	}
	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return TicketClaims{}, fmt.Errorf("%w: decode claims: %v", ErrInvalidTicket, err)
	}
	var claims TicketClaims
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		return TicketClaims{}, fmt.Errorf("%w: decode claims JSON: %v", ErrInvalidTicket, err)
	}
	if err := validateClaims(claims, options); err != nil {
		return TicketClaims{}, err
	}
	return claims, nil
}

func validateClaims(claims TicketClaims, options VerifyOptions) error {
	now := options.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	if claims.ID == "" || claims.PodUID == "" || claims.Node == "" || claims.Ref == "" || claims.Direction == "" || claims.SessionRef == "" || claims.HolderEpoch < 1 {
		return fmt.Errorf("%w: missing required claims", ErrInvalidTicket)
	}
	if now.Add(options.ClockSkew).Unix() < claims.NotBefore {
		return fmt.Errorf("%w: ticket is not active", ErrInvalidTicket)
	}
	if now.Add(-options.ClockSkew).Unix() >= claims.ExpiresAt {
		return fmt.Errorf("%w: expired at %d", ErrExpiredTicket, claims.ExpiresAt)
	}
	audience := options.Audience
	if audience == "" {
		audience = AudioBrokerAudience
	}
	if claims.Audience != audience || (options.Node != "" && claims.Node != options.Node) ||
		(options.Ref != "" && claims.Ref != options.Ref) ||
		(options.Direction != "" && claims.Direction != options.Direction) {
		return fmt.Errorf("%w: ticket scope mismatch", ErrInvalidTicket)
	}
	return nil
}

// PublicKeyID returns the stable SHA-256 fingerprint used as the JWS kid.
func PublicKeyID(publicKey ed25519.PublicKey) string {
	digest := sha256.Sum256(publicKey)
	return "sha256:" + hex.EncodeToString(digest[:])
}

// LoadOrCreateSigningKey loads a long-lived node key or atomically creates it.
// The key does not rotate automatically; explicit rotation can be added by an
// administrative command without changing the ticket format.
func LoadOrCreateSigningKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		return parsePrivateKey(data)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read signing key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create signing key directory: %w", err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate signing key: %w", err)
	}
	encoded, err := marshalPrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(path, encoded, 0o600); err != nil {
		if data, readErr := os.ReadFile(path); readErr == nil {
			return parsePrivateKey(data)
		}
		return nil, err
	}
	return privateKey, nil
}

// WritePublicKey atomically publishes the broker verification key.
func WritePublicKey(path string, publicKey ed25519.PublicKey) error {
	encoded, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		return fmt.Errorf("marshal public key: %w", err)
	}
	return writeFileAtomic(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: encoded}), 0o644)
}

// LoadPublicKey loads an Ed25519 public key published by the agent.
func LoadPublicKey(path string) (ed25519.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read public key: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, fmt.Errorf("invalid public key PEM")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse public key: %w", err)
	}
	publicKey, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("public key is not Ed25519")
	}
	return publicKey, nil
}

func marshalPrivateKey(privateKey ed25519.PrivateKey) ([]byte, error) {
	encoded, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, fmt.Errorf("marshal private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}), nil
}

func parsePrivateKey(data []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("invalid private key PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	privateKey, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is not Ed25519")
	}
	return privateKey, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create key directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".device-access-key-*")
	if err != nil {
		return fmt.Errorf("create temporary key: %w", err)
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(mode); err != nil {
		temporary.Close()
		return fmt.Errorf("chmod temporary key: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("write temporary key: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("sync temporary key: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close temporary key: %w", err)
	}
	if err := os.Rename(temporaryName, path); err != nil {
		return fmt.Errorf("publish key: %w", err)
	}
	return nil
}

func randomTicketID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", fmt.Errorf("generate ticket ID: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(id[:]), nil
}
