package linkerd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"time"

	"gopkg.in/yaml.v3"

	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const vault = "olares-linkerd-pki"

var webhooks = []struct{ service, section string }{
	{"linkerd-proxy-injector", "proxyInjector"},
	{"linkerd-sp-validator", "profileValidator"},
	{"linkerd-policy-validator", "policyValidator"},
}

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

// Pin the original trust anchors and credential identities. No private
// material is returned to the caller or stored in Helm history.
func trust(ctx context.Context, c client.Reader) (string, error) {
	return credentials(ctx, c, map[string]string{}, false)
}

func credentials(ctx context.Context, c client.Reader, bundles map[string]string, partial bool) (string, error) {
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
	// Guardian may rotate the issuer under this same CA. Check the signature,
	// key pair, subject and both copies on every read, and pin the CA and UIDs.
	for _, hook := range webhooks {
		name := hook.service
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
		if bundles == nil {
			continue
		}
		cfg, err := webhookConfig(ctx, c, name)
		if err != nil {
			return "", err
		}
		if cfg.Service == nil || cfg.Service.Name != name || cfg.Service.Namespace != Namespace || !bytes.Equal(cfg.CABundle, crt) {
			return "", fmt.Errorf("webhook trust mismatch for %s", name)
		}
		// Re-encode only the parsed public certificate. Never copy arbitrary
		// Secret bytes (including trailing PEM blocks) into a ConfigMap.
		public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
		if !bytes.Equal(public, crt) {
			return "", fmt.Errorf("unexpected webhook certificate data for %s", name)
		}
		bundles[hook.section] = string(public)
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

// linkerd-config embeds the chart values as a single YAML string. Keep the
// original key order, scalar types and comments outside these three fields.
func withBundles(raw string, bundles map[string]string) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil || len(doc.Content) != 1 {
		return "", fmt.Errorf("invalid Linkerd configuration")
	}
	field := func(node *yaml.Node, key string) *yaml.Node {
		if node == nil || node.Kind != yaml.MappingNode {
			return nil
		}
		var found *yaml.Node
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				if found != nil {
					return nil
				}
				found = node.Content[i+1]
			}
		}
		return found
	}
	changed := false
	for _, hook := range webhooks {
		v := field(field(doc.Content[0], hook.section), "caBundle")
		cert := bundles[hook.section]
		if v == nil || v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" || cert == "" {
			return "", fmt.Errorf("invalid Linkerd %s.caBundle", hook.section)
		}
		if v.Value != cert {
			v.SetString(cert)
			changed = true
		}
	}
	if !changed {
		return raw, nil
	}
	b, err := yaml.Marshal(&doc)
	return string(b), err
}

// Bootstrap runs the existing certificate Job. Once it has finished, mirror
// the verified admission certificates into the live ConfigMap, even on replay.
func syncBundles(ctx context.Context, c client.Client) error {
	bundles := map[string]string{}
	if _, err := credentials(ctx, c, bundles, false); err != nil {
		return err
	}
	const key = "ConfigMap/" + Namespace + "/linkerd-config"
	cm, err := readObject(ctx, c, key)
	if err != nil {
		return err
	}
	if !owner(cm, Name, Namespace) {
		return fmt.Errorf("foreign Linkerd configuration")
	}
	raw, _, _ := unstructured.NestedString(cm.Object, "data", "values")
	values, err := withBundles(raw, bundles)
	if err != nil || values == raw {
		return err
	}
	before := cm.DeepCopy()
	if err := unstructured.SetNestedField(cm.Object, values, "data", "values"); err != nil {
		return err
	}
	if err := c.Patch(ctx, cm, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
		return fmt.Errorf("sync Linkerd webhook bundles: %w", err)
	}
	return verifyBundles(ctx, c, bundles)
}

func verifyBundles(ctx context.Context, c client.Reader, bundles map[string]string) error {
	var cm core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "linkerd-config"}, &cm); err != nil {
		return err
	}
	values, err := withBundles(cm.Data["values"], bundles)
	if err != nil {
		return err
	}
	if values != cm.Data["values"] {
		return fmt.Errorf("Linkerd configuration is missing verified webhook certificates")
	}
	return nil
}
