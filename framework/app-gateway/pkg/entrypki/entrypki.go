// Package entrypki maintains the L4→app-gateway mTLS trust domain.
// It reuses Linkerd PKI rotation thresholds and ECDSA P-256 patterns but NEVER
// shares olares-linkerd-pki / mesh identity CA material.
package entrypki

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"maps"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// SecretName is the server credential used by the Gateway listener.
	SecretName       = "olares-l4-agw-mtls"
	ClientSecretName = "olares-l4-agw-client"
	signerSecretName = "olares-l4-agw-signer"
	// DefaultNamespace hosts the L4→AGW channel Service.
	DefaultNamespace = "os-gateway"

	RotateThreshold  = 10 * 24 * time.Hour
	CALifetimeDays   = 10950
	LeafLifetimeDays = 30

	keyCACrt     = "ca.crt"
	keyCAKey     = "ca.key"
	keyServerCrt = "tls.crt"
	keyServerKey = "tls.key"
	keyClientCrt = "client.crt"
	keyClientKey = "client.key"
)

// NeedsRotation reports whether a leaf is due for renewal or exceeds the current lifetime.
func NeedsRotation(certPEM []byte, now time.Time) (bool, time.Duration, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return false, 0, fmt.Errorf("invalid certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false, 0, err
	}
	rem := cert.NotAfter.Sub(now)
	return rotationDue(cert, now), rem, nil
}

// MaintainEntryMTLS ensures the Entry Secret exists and rotates leaves near expiry.
// When enabled is false, this is a no-op (does not create or mutate Secrets).
func MaintainEntryMTLS(ctx context.Context, c client.Client, ns string, enabled bool, now time.Time) error {
	if !enabled {
		return nil
	}
	if ns == "" {
		ns = DefaultNamespace
	}
	var signer corev1.Secret
	err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: signerSecretName}, &signer)
	if apierrors.IsNotFound(err) {
		// Persist the signer and publish the client credentials before updating
		// the shared Secret. Retain the trust anchor during the transition.
		var legacy corev1.Secret
		getErr := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: SecretName}, &legacy)
		switch {
		case getErr == nil:
			// Validate the existing key pair before persisting a migration.
			if _, _, err := signingPair(legacy.Data, now); err != nil {
				return err
			}
			signer.Data = map[string][]byte{keyCACrt: legacy.Data[keyCACrt], keyCAKey: legacy.Data[keyCAKey]}
		case apierrors.IsNotFound(getErr):
			// A surviving client credential means this is recovery, not bootstrap.
			// Generating a new CA here would silently replace the trust anchor.
			getErr := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: ClientSecretName}, &legacy)
			if getErr == nil {
				return fmt.Errorf("entry signer missing while client credential exists")
			}
			if !apierrors.IsNotFound(getErr) {
				return getErr
			}
			crt, key, err := issueCertificate(&x509.Certificate{
				Subject: pkix.Name{CommonName: "olares-entry-mtls-ca"}, IsCA: true, BasicConstraintsValid: true,
				NotBefore: now.Add(-time.Hour), NotAfter: now.Add(CALifetimeDays * 24 * time.Hour),
				KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
			}, nil, nil)
			if err != nil {
				return err
			}
			signer.Data = map[string][]byte{keyCACrt: crt, keyCAKey: key}
		default:
			return getErr
		}
		signer.ObjectMeta = metav1.ObjectMeta{Namespace: ns, Name: signerSecretName}
		if err := c.Create(ctx, &signer); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	ca, key, err := signingPair(signer.Data, now)
	if err != nil {
		return err
	}
	for _, l := range entryLeaves {
		if err := reconcileLeaf(ctx, c, ns, l, signer.Data[keyCACrt], ca, key, now); err != nil {
			return err
		}
	}
	return nil
}

type leaf struct {
	name, certKey, keyKey, peer string
	secretType                  corev1.SecretType
	usage                       x509.ExtKeyUsage
}

// Publish the client first so a migrated server never loses its trust anchor.
var entryLeaves = []leaf{
	{ClientSecretName, keyClientCrt, keyClientKey, "l4-bfl-proxy.entry.client", corev1.SecretTypeOpaque, x509.ExtKeyUsageClientAuth},
	{SecretName, keyServerCrt, keyServerKey, "app-gateway-l4-mtls.os-gateway.svc.cluster.local", corev1.SecretTypeTLS, x509.ExtKeyUsageServerAuth},
}

func signingPair(data map[string][]byte, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	pair, err := tls.X509KeyPair(data[keyCACrt], data[keyCAKey])
	if err != nil {
		return nil, nil, fmt.Errorf("load Entry signer: %w", err)
	}
	ca, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, nil, err
	}
	if block, tail := pem.Decode(data[keyCACrt]); block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(tail)) != 0 || !bytes.Equal(block.Bytes, ca.Raw) {
		return nil, nil, fmt.Errorf("expected a single Entry trust anchor")
	}
	key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
	if !ok || len(pair.Certificate) != 1 || ca.CheckSignatureFrom(ca) != nil || !ca.IsCA || ca.KeyUsage&x509.KeyUsageCertSign == 0 ||
		now.Before(ca.NotBefore) || !now.Add(RotateThreshold).Before(ca.NotAfter) {
		return nil, nil, fmt.Errorf("invalid Entry CA type, usage or validity")
	}
	return ca, key, nil
}

func reconcileLeaf(ctx context.Context, c client.Client, ns string, l leaf, caPEM []byte, ca *x509.Certificate, caKey *ecdsa.PrivateKey, now time.Time) error {
	var sec corev1.Secret
	err := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: l.name}, &sec)
	isNew := apierrors.IsNotFound(err)
	if err != nil && !isNew {
		return err
	}
	cert, key := sec.Data[l.certKey], sec.Data[l.keyKey]
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if !validLeaf(l, cert, key, roots, now) {
		start := now.Add(-time.Hour)
		cert, key, err = issueCertificate(&x509.Certificate{
			Subject: pkix.Name{CommonName: l.peer}, DNSNames: []string{l.peer},
			NotBefore: start, NotAfter: start.Add(LeafLifetimeDays * 24 * time.Hour),
			KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage: []x509.ExtKeyUsage{l.usage},
		}, ca, caKey)
		if err != nil {
			return err
		}
	}
	data := map[string][]byte{keyCACrt: caPEM, l.certKey: cert, l.keyKey: key}
	if isNew {
		sec = corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: l.name}, Type: l.secretType, Data: data}
		return c.Create(ctx, &sec)
	}
	if maps.EqualFunc(sec.Data, data, bytes.Equal) {
		return nil
	}
	// Secret type is immutable. Existing Opaque server Secrets remain Opaque.
	sec.Data = data
	return c.Update(ctx, &sec)
}

func validLeaf(l leaf, cert, key []byte, roots *x509.CertPool, now time.Time) bool {
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || len(pair.Certificate) != 1 || leaf.IsCA || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != l.peer ||
		len(leaf.IPAddresses)+len(leaf.URIs)+len(leaf.EmailAddresses)+len(leaf.UnknownExtKeyUsage) != 0 ||
		len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != l.usage || rotationDue(leaf, now) {
		return false
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: l.peer, KeyUsages: []x509.ExtKeyUsage{l.usage}, CurrentTime: now})
	return err == nil
}

func rotationDue(cert *x509.Certificate, now time.Time) bool {
	return cert.NotAfter.Sub(now) <= RotateThreshold || cert.NotAfter.Sub(cert.NotBefore) > LeafLifetimeDays*24*time.Hour
}

// An absent issuer creates a self-signed root. Go generates the certificate serial.
func issueCertificate(template, issuer *x509.Certificate, signer crypto.Signer) ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	if issuer == nil {
		issuer, signer = template, key
	} else if issuer.NotAfter.Before(template.NotAfter) {
		template.NotAfter = issuer.NotAfter
	}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer, &key.PublicKey, signer)
	if err != nil {
		return nil, nil, err
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: private}), nil
}
