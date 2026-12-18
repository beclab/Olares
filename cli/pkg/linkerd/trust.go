package linkerd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"time"

	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const vault = "olares-linkerd-pki"

var webhooks = []string{"linkerd-proxy-injector", "linkerd-sp-validator", "linkerd-policy-validator"}

func certificate(crt, key []byte, now time.Time) (*x509.Certificate, error) {
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil {
		return nil, fmt.Errorf("invalid certificate or private key")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, fmt.Errorf("invalid or expired certificate")
	}
	return leaf, nil
}

// Read the signer only through the installer client. Only a digest of public
// certificates leaves this function; never place PKI material in a release.
func trust(ctx context.Context, c client.Reader) (string, error) {
	return credentials(ctx, c, true, false)
}

func credentials(ctx context.Context, c client.Reader, checkBundles, partial bool) (string, error) {
	h := sha256.New()
	get := func(name string, o client.Object) error {
		if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name}, o); err != nil {
			return err
		}
		if o.GetUID() == "" || o.GetDeletionTimestamp() != nil {
			return fmt.Errorf("invalid Linkerd credential %s", name)
		}
		h.Write([]byte(o.GetUID()))
		return nil
	}
	now := time.Now()
	var src, issuer core.Secret
	var roots core.ConfigMap
	if err := get(vault, &src); err != nil {
		return "", err
	}
	if err := get("linkerd-identity-issuer", &issuer); err != nil && !(partial && apierrors.IsNotFound(err)) {
		return "", err
	}
	if err := get("linkerd-identity-trust-roots", &roots); err != nil && !(partial && apierrors.IsNotFound(err)) {
		return "", err
	}
	ca, err := certificate(src.Data["ca.crt"], src.Data["ca.key"], now)
	if err != nil || !ca.IsCA || ca.CheckSignatureFrom(ca) != nil ||
		roots.UID != "" && roots.Data["ca-bundle.crt"] != string(src.Data["ca.crt"]) {
		return "", fmt.Errorf("invalid Linkerd trust anchor")
	}
	signer, err := certificate(src.Data["issuer.crt"], src.Data["issuer.key"], now)
	if err != nil || !signer.IsCA || signer.Subject.CommonName != "identity.linkerd.cluster.local" || signer.CheckSignatureFrom(ca) != nil ||
		issuer.UID != "" && (!bytes.Equal(issuer.Data["crt.pem"], src.Data["issuer.crt"]) || !bytes.Equal(issuer.Data["key.pem"], src.Data["issuer.key"])) {
		return "", fmt.Errorf("inconsistent Linkerd identity issuer")
	}
	h.Write(ca.Raw)
	h.Write(signer.Raw)
	for _, name := range webhooks {
		var secret core.Secret
		if err := get(name+"-k8s-tls", &secret); err != nil {
			if partial && apierrors.IsNotFound(err) {
				continue
			}
			return "", err
		}
		crt := secret.Data[core.TLSCertKey]
		cert, err := certificate(crt, secret.Data[core.TLSPrivateKeyKey], now)
		if err != nil || cert.VerifyHostname(name+"."+Namespace+".svc") != nil {
			return "", fmt.Errorf("invalid TLS identity for %s", name)
		}
		h.Write(cert.Raw)
		if !checkBundles {
			continue
		}
		cfg, err := webhookConfig(ctx, c, name)
		if err != nil {
			return "", err
		}
		if cfg.Service == nil || cfg.Service.Name != name || cfg.Service.Namespace != Namespace || !bytes.Equal(cfg.CABundle, crt) {
			return "", fmt.Errorf("webhook trust mismatch for %s", name)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func webhookConfig(ctx context.Context, c client.Reader, name string) (admission.WebhookClientConfig, error) {
	k := client.ObjectKey{Name: name + "-webhook-config"}
	if name == "linkerd-proxy-injector" {
		var w admission.MutatingWebhookConfiguration
		if err := c.Get(ctx, k, &w); err != nil {
			return admission.WebhookClientConfig{}, err
		}
		if w.DeletionTimestamp == nil && len(w.Webhooks) == 1 {
			return w.Webhooks[0].ClientConfig, nil
		}
	} else {
		var w admission.ValidatingWebhookConfiguration
		if err := c.Get(ctx, k, &w); err != nil {
			return admission.WebhookClientConfig{}, err
		}
		if w.DeletionTimestamp == nil && len(w.Webhooks) == 1 {
			return w.Webhooks[0].ClientConfig, nil
		}
	}
	return admission.WebhookClientConfig{}, fmt.Errorf("invalid webhook configuration %s", k.Name)
}
