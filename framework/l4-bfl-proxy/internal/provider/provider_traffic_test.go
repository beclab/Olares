package provider

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/beclab/l4-bfl-proxy/internal/message"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"math/big"
	ctrlcache "sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"testing"
	"time"
)

func TestUnavailableEntryUsersDistinguishesBootstrapAndLostCertificate(t *testing.T) {
	for _, tc := range []struct {
		name, status, zone, ephemeral string
		serving, wantUnavailable      bool
	}{
		{name: "first activation", status: "network_activating"},
		{name: "activation with published zone but missing certificate", status: "network_activating", zone: "alice.example.test", wantUnavailable: true},
		{name: "published zone but missing certificate", zone: "alice.example.test", wantUnavailable: true},
		{name: "completed with lost zone", status: "completed", wantUnavailable: true},
		{name: "waiting for reset with lost zone", status: "wait_reset_password", wantUnavailable: true},
		{name: "existing user serving", zone: "alice.example.test", serving: true},
		{name: "pending invite uses the owner listener", ephemeral: "true", zone: "alice.example.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{
				userAnnotationWizard: tc.status, userAnnotationZone: tc.zone, userAnnotationIsEphemeral: tc.ephemeral,
				userAnnotationDid: "test-did",
			}}}
			var serving []*message.UserInfo
			if tc.serving {
				serving = []*message.UserInfo{{Name: user.Name, SSL: &message.SSLConfig{Zone: tc.zone}}}
			}
			got := unavailableEntryUsers([]iamv1alpha2.User{user}, serving)
			if tc.wantUnavailable && (len(got) != 1 || got[0] != user.Name) || !tc.wantUnavailable && len(got) != 0 {
				t.Fatalf("unavailable Entry users = %v", got)
			}
		})
	}
}

type testEntryCache struct {
	ctrlcache.Cache
	reader client.Reader
}

func (c testEntryCache) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	return c.reader.Get(ctx, key, obj, opts...)
}

func (c testEntryCache) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	return c.reader.List(ctx, list, opts...)
}

func TestPublishedUserWithBrokenTLSProducesUnavailableSnapshot(t *testing.T) {
	user := iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{
		userAnnotationDid: "test-did", userAnnotationZone: "alice.example.test", userAnnotationOwnerRole: "owner",
	}}}
	for _, data := range []map[string]string{nil, {"zone": "alice.example.test"}, {"zone": "alice.example.test", "cert": "invalid"}} {
		cache := testEntryCache{reader: fake.NewClientBuilder().WithObjects(&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: "user-space-alice", Name: "zone-ssl-config"}, Data: data,
		}).Build()}
		p := &Provider{cache: cache, cfg: &Config{UserNamespacePrefix: "user-space"}}
		users := []iamv1alpha2.User{user}
		serving, err := p.listUsers(t.Context(), users, nil, nil)
		if err != nil || len(serving) != 0 {
			t.Fatalf("invalid TLS should withdraw the old snapshot: serving=%d error=%v", len(serving), err)
		}
		if got := unavailableEntryUsers(users, serving); len(got) != 1 || got[0] != user.Name {
			t.Fatalf("lost HTTPS obligation: unavailable=%v", got)
		}
	}
}

func TestOnlyLiveEntryClientCredentialIsPublished(t *testing.T) {
	ctx := t.Context()
	issuer, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	cert := func(template *x509.Certificate, public *ecdsa.PublicKey) []byte {
		der, err := x509.CreateCertificate(rand.Reader, template, root, public, issuer)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"l4-bfl-proxy.entry.client"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, NotBefore: root.NotBefore, NotAfter: root.NotAfter}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: entryMTLSSecretName, Namespace: entryMTLSNamespace}, Data: map[string][]byte{"ca.crt": cert(root, &issuer.PublicKey), "client.crt": cert(leaf, &key.PublicKey), "client.key": pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw})}}
	p := &Provider{apiReader: fake.NewClientBuilder().WithObjects(sec).Build()}
	m := p.loadEntryMTLS(ctx)
	if !m.Ready() || !sameEntry(m, p.loadEntryMTLS(ctx)) || sameEntry(m, nil) {
		t.Fatal("failed to publish dedicated client material")
	}
	for _, mutate := range []func(*corev1.Secret){
		func(s *corev1.Secret) { s.Data["ca.key"] = []byte("unexpected") },
		func(s *corev1.Secret) { s.Data["client.key"] = nil },
		func(s *corev1.Secret) { s.Data["ca.crt"] = append(s.Data["ca.crt"], s.Data["ca.crt"]...) },
		func(s *corev1.Secret) {
			leaf.DNSNames = []string{"wrong.example"}
			s.Data["client.crt"] = cert(leaf, &key.PublicKey)
		},
	} {
		s := sec.DeepCopy()
		mutate(s)
		if validEntrySecret(s) {
			t.Fatal("accepted invalid Entry credential")
		}
	}
}
