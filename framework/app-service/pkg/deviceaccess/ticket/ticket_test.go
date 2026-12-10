package ticket

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTicketRoundTripAndScope(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_796_600_000, 0)
	claims, err := NewTicketClaims(ClaimsInput{
		Node: "olares", Namespace: "demo-owner", PodName: "demo-123", PodUID: "pod-uid",
		Workload: "demo", AdapterRef: "devices.bytetrade.io/bluetooth-p-1", Adapter: "hci0",
		Address: "93:BD:9A:61:CD:DD", Ref: "devices.bytetrade.io/audio-bt-s-1",
		Direction: "capture", GrantRevision: "sha256:revision",
		SessionRef: "bt-session", HolderEpoch: 2,
	}, now, DefaultTicketTTL)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := SignTicket(privateKey, claims)
	if err != nil {
		t.Fatal(err)
	}
	got, err := VerifyTicket(publicKey, ticket, VerifyOptions{
		Now: now.Add(time.Second), Node: "olares", Ref: claims.Ref, Direction: "capture",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.PodUID != "pod-uid" || got.SessionRef != "bt-session" || got.HolderEpoch != 2 || got.ID == "" {
		t.Fatalf("unexpected claims: %#v", got)
	}
	if _, err := VerifyTicket(publicKey, ticket, VerifyOptions{Now: now, Direction: "playback"}); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("scope mismatch error = %v, want ErrInvalidTicket", err)
	}
	if _, err := VerifyTicket(publicKey, ticket, VerifyOptions{Now: now.Add(DefaultTicketTTL)}); !errors.Is(err, ErrExpiredTicket) {
		t.Fatalf("expiry error = %v, want ErrExpiredTicket", err)
	}
}

func TestLoadOrCreateSigningKeyPersistsIdentity(t *testing.T) {
	directory := t.TempDir()
	privatePath := filepath.Join(directory, "state", "ticket-signing.key")
	publicPath := filepath.Join(directory, "runtime", "ticket-signing.pub")

	first, err := LoadOrCreateSigningKey(privatePath)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreateSigningKey(privatePath)
	if err != nil {
		t.Fatal(err)
	}
	if PublicKeyID(first.Public().(ed25519.PublicKey)) != PublicKeyID(second.Public().(ed25519.PublicKey)) {
		t.Fatal("key identity changed across reload")
	}
	if err := WritePublicKey(publicPath, first.Public().(ed25519.PublicKey)); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPublicKey(publicPath)
	if err != nil {
		t.Fatal(err)
	}
	if PublicKeyID(loaded) != PublicKeyID(first.Public().(ed25519.PublicKey)) {
		t.Fatal("published public key does not match private key")
	}
	info, err := os.Stat(privatePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("private key mode = %o, want 600", info.Mode().Perm())
	}
}
