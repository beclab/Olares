package entrypki

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestMaintainDisabledNoop(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	if err := MaintainEntryMTLS(context.Background(), c, DefaultNamespace, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	var sec corev1.Secret
	err := c.Get(context.Background(), types.NamespacedName{Namespace: DefaultNamespace, Name: SecretName}, &sec)
	if err == nil {
		t.Fatal("disabled must not create secret")
	}
}

func TestMaintainPublishesSeparateSignerAndClientCredentials(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	now := time.Now().UTC()
	legacy, err := publishedMaterial(t, now)
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: DefaultNamespace, Name: SecretName},
		Data: map[string][]byte{keyCACrt: legacy.CACrt, keyCAKey: legacy.CAKey,
			keyServerCrt: legacy.ServerCrt, keyServerKey: legacy.ServerKey,
			keyClientCrt: legacy.ClientCrt, keyClientKey: legacy.ClientKey},
	}).Build()
	if err := MaintainEntryMTLS(ctx, c, DefaultNamespace, true, now); err != nil {
		t.Fatal(err)
	}
	get := func(name string) *corev1.Secret {
		t.Helper()
		sec := &corev1.Secret{}
		if err := c.Get(ctx, types.NamespacedName{Namespace: DefaultNamespace, Name: name}, sec); err != nil {
			t.Fatal(err)
		}
		return sec
	}
	signer, server, client := get(signerSecretName), get(SecretName), get(ClientSecretName)
	if len(signer.Data) != 2 || len(signer.Data[keyCAKey]) == 0 ||
		len(server.Data) != 3 || len(server.Data[keyServerKey]) == 0 ||
		len(client.Data) != 3 || len(client.Data[keyClientKey]) == 0 {
		t.Fatal("credentials were not separated by consumer")
	}
	if !bytes.Equal(server.Data[keyCACrt], legacy.CACrt) || !bytes.Equal(client.Data[keyCACrt], legacy.CACrt) {
		t.Fatal("migration changed the trust anchor")
	}
	if err := c.Delete(ctx, client); err != nil {
		t.Fatal(err)
	}
	if err := MaintainEntryMTLS(ctx, c, DefaultNamespace, true, now); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(get(ClientSecretName).Data[keyClientCrt], client.Data[keyClientCrt]) {
		t.Fatal("missing client credential was not reissued")
	}
	if err := MaintainEntryMTLS(ctx, c, DefaultNamespace, true, now.Add(21*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(get(SecretName).Data[keyServerCrt], server.Data[keyServerCrt]) {
		t.Fatal("expiring server credential was not rotated")
	}
}

func TestNeedsRotationThreshold(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	mat, err := publishedMaterial(t, now)
	if err != nil {
		t.Fatal(err)
	}
	expiry := now.Add(30*24*time.Hour - time.Hour)
	for _, tt := range []struct {
		at     time.Time
		rotate bool
	}{
		{now, false},
		{expiry.Add(-10*24*time.Hour - time.Second), false},
		{expiry.Add(-10 * 24 * time.Hour), true},
		{expiry, true},
	} {
		need, remaining, err := NeedsRotation(mat.ServerCrt, tt.at)
		if err != nil || need != tt.rotate || remaining != expiry.Sub(tt.at) {
			t.Fatalf("at %s: rotate=%t remaining=%s err=%v", tt.at, need, remaining, err)
		}
	}
}

func TestMaintainMigratesLongLivedLeavesOnce(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	maintain := func() {
		t.Helper()
		if err := MaintainEntryMTLS(ctx, c, DefaultNamespace, true, now); err != nil {
			t.Fatal(err)
		}
	}
	get := func(name string) *corev1.Secret {
		t.Helper()
		var sec corev1.Secret
		if err := c.Get(ctx, types.NamespacedName{Namespace: DefaultNamespace, Name: name}, &sec); err != nil {
			t.Fatal(err)
		}
		return &sec
	}
	maintain()
	signer := get(signerSecretName)
	ca, err := parseCertificate(signer.Data[keyCACrt])
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(signer.Data[keyCACrt], signer.Data[keyCAKey])
	if err != nil {
		t.Fatal(err)
	}
	leaves := []struct{ name, cert, key string }{
		{SecretName, keyServerCrt, keyServerKey},
		{ClientSecretName, keyClientCrt, keyClientKey},
	}
	previous := make(map[string]*corev1.Secret, len(leaves))
	for _, leaf := range leaves {
		sec := get(leaf.name)
		template, err := parseCertificate(sec.Data[leaf.cert])
		if err != nil {
			t.Fatal(err)
		}
		template.NotAfter = now.Add(365 * 24 * time.Hour)
		der, err := x509.CreateCertificate(rand.Reader, template, ca, template.PublicKey, pair.PrivateKey)
		if err != nil {
			t.Fatal(err)
		}
		sec.Data[leaf.cert] = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		if err := c.Update(ctx, sec); err != nil {
			t.Fatal(err)
		}
		previous[leaf.name] = sec
	}

	maintain()
	renewed := make(map[string]*corev1.Secret, len(leaves))
	for _, leaf := range leaves {
		sec := get(leaf.name)
		cert, err := parseCertificate(sec.Data[leaf.cert])
		if err != nil {
			t.Fatal(err)
		}
		old := previous[leaf.name]
		if cert.NotAfter.Sub(cert.NotBefore) != 30*24*time.Hour ||
			bytes.Equal(sec.Data[leaf.key], old.Data[leaf.key]) || !bytes.Equal(sec.Data[keyCACrt], signer.Data[keyCACrt]) {
			t.Fatalf("%s did not move to a new key and 30-day certificate under the same CA", leaf.name)
		}
		renewed[leaf.name] = sec
	}

	maintain()
	for _, leaf := range leaves {
		if get(leaf.name).ResourceVersion != renewed[leaf.name].ResourceVersion {
			t.Fatalf("%s was rewritten after successful migration", leaf.name)
		}
	}
	if get(signerSecretName).ResourceVersion != signer.ResourceVersion {
		t.Fatal("renewal rewrote the signer")
	}
}

func TestBootstrapLeafIdentityAndPurpose(t *testing.T) {
	now := time.Now().UTC()
	mat, err := publishedMaterial(t, now)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(mat.CACrt) {
		t.Fatal("could not load issuer")
	}
	for _, tc := range []struct {
		pem      []byte
		name     string
		usage    x509.ExtKeyUsage
		wrongUse x509.ExtKeyUsage
	}{
		{mat.ServerCrt, "app-gateway-l4-mtls.os-gateway.svc.cluster.local", x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		{mat.ClientCrt, "l4-bfl-proxy.entry.client", x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	} {
		cert, err := parseCertificate(tc.pem)
		if err != nil {
			t.Fatal(err)
		}
		opts := x509.VerifyOptions{Roots: roots, DNSName: tc.name, KeyUsages: []x509.ExtKeyUsage{tc.usage}, CurrentTime: now}
		if _, err := cert.Verify(opts); err != nil {
			t.Fatalf("%s certificate unexpectedly rejected: %v", tc.name, err)
		}
		opts.DNSName = "unrelated.example"
		if _, err := cert.Verify(opts); err == nil {
			t.Fatalf("%s certificate accepted for the wrong peer", tc.name)
		}
		opts.DNSName = tc.name
		opts.KeyUsages = []x509.ExtKeyUsage{tc.wrongUse}
		if _, err := cert.Verify(opts); err == nil {
			t.Fatalf("%s certificate accepted for the wrong TLS role", tc.name)
		}
	}
}

func TestMaintainPreservesTrustWhenSignerIsMissing(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	if err := MaintainEntryMTLS(ctx, c, "", true, now); err != nil {
		t.Fatal(err)
	}
	get := func(name string) *corev1.Secret {
		t.Helper()
		var sec corev1.Secret
		if err := c.Get(ctx, types.NamespacedName{Namespace: DefaultNamespace, Name: name}, &sec); err != nil {
			t.Fatal(err)
		}
		return &sec
	}
	clientSecret := get(ClientSecretName)
	signer := get(signerSecretName)
	if err := c.Delete(ctx, signer); err != nil {
		t.Fatal(err)
	}
	// An isolated server secret also lacks the signing key.
	if err := MaintainEntryMTLS(ctx, c, "", true, now); err == nil {
		t.Fatal("missing signer with isolated server credential must fail")
	}
	if err := c.Delete(ctx, get(SecretName)); err != nil {
		t.Fatal(err)
	}
	if err := MaintainEntryMTLS(ctx, c, "", true, now); err == nil {
		t.Fatal("missing signer with only a client credential must fail")
	}
	var missing corev1.Secret
	if err := c.Get(ctx, types.NamespacedName{Namespace: DefaultNamespace, Name: signerSecretName}, &missing); !apierrors.IsNotFound(err) {
		t.Fatalf("unexpected signer lookup result: %v", err)
	}
	if get(ClientSecretName).ResourceVersion != clientSecret.ResourceVersion {
		t.Fatal("failed recovery modified the surviving credential")
	}
	if err := c.Delete(ctx, clientSecret); err != nil {
		t.Fatal(err)
	}
	if err := MaintainEntryMTLS(ctx, c, "", true, now); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(get(signerSecretName).Data[keyCACrt], signer.Data[keyCACrt]) {
		t.Fatal("fresh bootstrap reused the prior CA")
	}
}

// Use the published Secret formats to construct fixtures for older installations.
type issuedMaterial struct{ CACrt, CAKey, ServerCrt, ServerKey, ClientCrt, ClientKey []byte }

func publishedMaterial(t *testing.T, now time.Time) (*issuedMaterial, error) {
	t.Helper()
	c := fake.NewClientBuilder().Build()
	if err := MaintainEntryMTLS(t.Context(), c, DefaultNamespace, true, now); err != nil {
		return nil, err
	}
	get := func(name string) map[string][]byte {
		t.Helper()
		var s corev1.Secret
		if err := c.Get(t.Context(), types.NamespacedName{Namespace: DefaultNamespace, Name: name}, &s); err != nil {
			t.Fatal(err)
		}
		return s.Data
	}
	ca, server, client := get(signerSecretName), get(SecretName), get(ClientSecretName)
	return &issuedMaterial{ca[keyCACrt], ca[keyCAKey], server[keyServerCrt], server[keyServerKey], client[keyClientCrt], client[keyClientKey]}, nil
}

func parseCertificate(data []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("invalid certificate PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}

func TestLegacyMismatchedSignerDoesNotReplaceTrust(t *testing.T) {
	now := time.Now().UTC()
	valid, err := publishedMaterial(t, now)
	if err != nil {
		t.Fatal(err)
	}
	legacy := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: DefaultNamespace, Name: SecretName},
		Data:       map[string][]byte{keyCACrt: valid.CACrt, keyCAKey: valid.ClientKey},
	}
	c := fake.NewClientBuilder().WithObjects(legacy).Build()
	if err := MaintainEntryMTLS(t.Context(), c, DefaultNamespace, true, now); err == nil {
		t.Fatal("mismatched issuer migrated")
	}
	for _, name := range []string{signerSecretName, ClientSecretName} {
		if err := c.Get(t.Context(), types.NamespacedName{Namespace: DefaultNamespace, Name: name}, &corev1.Secret{}); !apierrors.IsNotFound(err) {
			t.Fatalf("unexpected credential %s after failed migration: %v", name, err)
		}
	}
}

func TestEntryHandshake(t *testing.T) {
	now := time.Now().UTC()
	m, err := publishedMaterial(t, now)
	if err != nil {
		t.Fatal(err)
	}
	other, err := publishedMaterial(t, now)
	if err != nil {
		t.Fatal(err)
	}
	server, err := tls.X509KeyPair(m.ServerCrt, m.ServerKey)
	if err != nil {
		t.Fatal(err)
	}
	pair := func(m *issuedMaterial) []tls.Certificate {
		c, err := tls.X509KeyPair(m.ClientCrt, m.ClientKey)
		if err != nil {
			t.Fatal(err)
		}
		return []tls.Certificate{c}
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(m.CACrt) {
		t.Fatal("missing root")
	}
	const host = "app-gateway-l4-mtls.os-gateway.svc.cluster.local"
	for _, tc := range []struct {
		name, host string
		certs      []tls.Certificate
		at         time.Time
		ok         bool
	}{
		{"valid", host, pair(m), now, true}, {"wrong-server", "wrong.example", pair(m), now, false},
		{"wrong-issuer", host, pair(other), now, false}, {"missing", host, nil, now, false},
		{"expired", host, pair(m), now.Add(31 * 24 * time.Hour), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			clock := func() time.Time { return tc.at }
			s := tls.Server(a, &tls.Config{Certificates: []tls.Certificate{server}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, Time: clock})
			c := tls.Client(b, &tls.Config{Certificates: tc.certs, ServerName: tc.host, RootCAs: roots, Time: clock})
			result := make(chan error, 1)
			go func() { result <- s.HandshakeContext(ctx) }()
			clientErr := c.HandshakeContext(ctx)
			if clientErr == nil {
				b.Close()
			}
			serverErr := <-result
			if ctx.Err() != nil || (clientErr == nil && serverErr == nil) != tc.ok {
				t.Fatalf("unexpected handshake: client=%v server=%v", clientErr, serverErr)
			}
		})
	}
	for _, ca := range [][]byte{append(bytes.Clone(m.CACrt), other.CACrt...), append(bytes.Clone(m.CACrt), []byte("garbage")...)} {
		if _, _, err := signingPair(map[string][]byte{keyCACrt: ca, keyCAKey: m.CAKey}, now); err == nil {
			t.Fatal("accepted additional trust material")
		}
	}
}
